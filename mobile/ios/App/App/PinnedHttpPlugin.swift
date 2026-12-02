import Capacitor
import Foundation
import Security

@objc(PinnedHttpPlugin)
public final class PinnedHttpPlugin: CAPPlugin, CAPBridgedPlugin {
    public let identifier = "PinnedHttpPlugin"
    public let jsName = "PinnedHttp"
    public let pluginMethods: [CAPPluginMethod] = [
        CAPPluginMethod(name: "request", returnType: CAPPluginReturnPromise),
        CAPPluginMethod(name: "readPairing", returnType: CAPPluginReturnPromise),
        CAPPluginMethod(name: "savePairing", returnType: CAPPluginReturnPromise)
    ]
    private var connection: (identity: PinnedSession, session: URLSession)?

    private var pairingItem: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: "dev.bussanq.bqbot.mobile",
         kSecAttrAccount as String: "paired-host-v1"]
    }

    @objc func readPairing(_ call: CAPPluginCall) {
        var query = pairingItem
        query[kSecReturnData as String] = true
        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        if status == errSecItemNotFound {
            call.resolve()
        } else if status == errSecSuccess, let data = item as? Data, let record = String(data: data, encoding: .utf8) {
            call.resolve(["record": record])
        } else {
            call.reject("无法读取此设备的配对凭据。")
        }
    }

    @objc func savePairing(_ call: CAPPluginCall) {
        guard let record = call.getString("record") else { call.reject("缺少配对凭据。"); return }
        let value: [String: Any] = [kSecValueData as String: Data(record.utf8),
                                    kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly]
        var status = SecItemUpdate(pairingItem as CFDictionary, value as CFDictionary)
        if status == errSecItemNotFound {
            let item = pairingItem.merging(value) { _, updated in updated }
            status = SecItemAdd(item as CFDictionary, nil)
        }
        if status == errSecSuccess { call.resolve() } else { call.reject("保存设备配对凭据失败。") }
    }

    @objc func request(_ call: CAPPluginCall) {
        guard let origin = call.getString("origin"), let base = URLComponents(string: origin),
              base.scheme == "https", base.host != nil, base.user == nil, base.password == nil,
              base.path.isEmpty, base.query == nil, base.fragment == nil, let baseURL = base.url,
              let path = call.getString("path"), path == "/pair" || path == "/logout" || path.hasPrefix("/api/"),
              let url = URL(string: origin + path), let pin = call.getString("pin"),
              pin.hasPrefix("sha256/"), Data(base64Encoded: String(pin.dropFirst(7)))?.count == 32 else {
            call.reject("无效的配对地址或公钥指纹。")
            return
        }
        let session: URLSession
        if let current = connection, current.identity.origin == baseURL, current.identity.pin == pin {
            session = current.session
        } else {
            connection?.session.finishTasksAndInvalidate()
            let identity = PinnedSession(origin: baseURL, pin: pin)
            session = identity.makeSession()
            connection = (identity, session)
        }
        var request = URLRequest(url: url)
        request.setValue(origin, forHTTPHeaderField: "Origin")
        if let body = call.getString("body") {
            request.httpMethod = "POST"
            request.httpBody = Data(body.utf8)
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        if let token = call.getString("token") {
            request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
        }
        if let etag = call.getString("etag") {
            request.setValue(etag, forHTTPHeaderField: "If-None-Match")
        }
        session.dataTask(with: request) { data, response, error in
            if let error = error as? URLError {
                switch error.code {
                case .cancelled, .userCancelledAuthentication, .secureConnectionFailed, .serverCertificateUntrusted,
                     .serverCertificateHasBadDate, .serverCertificateNotYetValid, .serverCertificateHasUnknownRoot:
                    call.reject("无法验证主机证书或公钥，请核对电脑后重新扫码。", "PIN_VALIDATION")
                default:
                    call.reject(error.localizedDescription)
                }
                return
            }
            guard let response = response as? HTTPURLResponse, error == nil else {
                call.reject("无法连接到配对主机。")
                return
            }
            call.resolve(["status": response.statusCode, "text": data.flatMap { String(data: $0, encoding: .utf8) } ?? "",
                          "etag": response.value(forHTTPHeaderField: "ETag") ?? ""])
        }.resume()
    }

    deinit {
        connection?.session.invalidateAndCancel()
    }
}
