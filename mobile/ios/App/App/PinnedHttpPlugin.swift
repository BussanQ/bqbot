import Capacitor
import Chatlink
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
    private let transport = ChatlinkTransport()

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
            // An empty result object means there is no saved host on this device.
            call.resolve([:])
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
        if status == errSecSuccess {
            transport.close()
            call.resolve()
        } else {
            call.reject("保存设备配对凭据失败。")
        }
    }

    @objc func request(_ call: CAPPluginCall) {
        let origin = call.getString("origin") ?? ""
        let pin = call.getString("pin") ?? ""
        let route = call.getString("tailcat") ?? ""
        let path = call.getString("path") ?? ""
        let token = call.getString("token") ?? ""
        let body = call.getString("body") ?? ""
        let etag = call.getString("etag") ?? ""
        DispatchQueue.global(qos: .userInitiated).async { [transport] in
            do {
                let reply = try transport.request(origin, pin: pin, route: route, path: path, token: token, body: body, etag: etag)
                call.resolve(["status": reply.status, "text": reply.text, "etag": reply.etag])
            } catch {
                if error.localizedDescription == "PIN_VALIDATION" {
                    call.reject("无法验证主机证书或公钥，请核对电脑后重新扫码。", "PIN_VALIDATION")
                } else {
                    call.reject(error.localizedDescription)
                }
            }
        }
    }

    deinit { transport.close() }
}
