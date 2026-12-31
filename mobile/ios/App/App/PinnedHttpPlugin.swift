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
        CAPPluginMethod(name: "openStream", returnType: CAPPluginReturnCallback),
        CAPPluginMethod(name: "closeStream", returnType: CAPPluginReturnPromise),
        CAPPluginMethod(name: "readPairing", returnType: CAPPluginReturnPromise),
        CAPPluginMethod(name: "savePairing", returnType: CAPPluginReturnPromise)
    ]
    private let transport = ChatlinkTransport()
    private let streamLock = NSLock()
    private var streams: [String: StreamSlot] = [:]

    private final class StreamSlot {
        private let lock = NSLock()
        private var closed = false
        private var cancelFn: (() -> Void)?

        var isClosed: Bool {
            lock.lock()
            defer { lock.unlock() }
            return closed
        }

        func attach(_ fn: @escaping () -> Void) {
            lock.lock()
            let alreadyClosed = closed
            if !alreadyClosed {
                cancelFn = fn
            }
            lock.unlock()
            if alreadyClosed {
                fn()
            }
        }

        func close() {
            lock.lock()
            closed = true
            let fn = cancelFn
            cancelFn = nil
            lock.unlock()
            fn?()
        }
    }

    private final class StreamEmitter {
        let id: String
        private let call: CAPPluginCall
        private weak var plugin: PinnedHttpPlugin?
        private weak var slot: StreamSlot?
        private let lock = NSLock()
        private var finished = false

        init(id: String, call: CAPPluginCall, plugin: PinnedHttpPlugin, slot: StreamSlot) {
            self.id = id
            self.call = call
            self.plugin = plugin
            self.slot = slot
        }

        func sendOpen(_ status: Int) {
            lock.lock()
            let done = finished
            lock.unlock()
            if done { return }
            call.resolve(["id": id, "kind": "open", "status": status])
        }

        func sendEvent(_ event: String, data: String) {
            lock.lock()
            let done = finished
            lock.unlock()
            if done { return }
            call.resolve(["id": id, "kind": "event", "event": event, "data": data])
        }

        func finish(error: String? = nil, code: String? = nil) {
            lock.lock()
            if finished {
                lock.unlock()
                return
            }
            finished = true
            lock.unlock()
            if let slot {
                plugin?.removeStream(id: id, slot: slot)
            }
            var payload: [String: Any] = ["id": id, "kind": "close"]
            if let error, !error.isEmpty {
                payload["error"] = error
            }
            if let code, !code.isEmpty {
                payload["code"] = code
            }
            call.keepAlive = false
            call.resolve(payload)
            plugin?.bridge?.releaseCall(call)
        }
    }

    private final class ChatlinkStreamBridge: NSObject, ChatlinkStreamListenerProtocol {
        private let emitter: StreamEmitter

        init(emitter: StreamEmitter) {
            self.emitter = emitter
        }

        func onOpen(_ status: Int) {
            emitter.sendOpen(status)
        }

        func onEvent(_ event: String?, data: String?) {
            emitter.sendEvent(event ?? "", data: data ?? "")
        }

        func onClose(_ errMsg: String?) {
            if errMsg == "PIN_VALIDATION" {
                emitter.finish(error: "无法验证主机证书或公钥，请核对电脑后重新扫码。", code: "PIN_VALIDATION")
            } else {
                emitter.finish(error: errMsg)
            }
        }
    }

    private final class SystemStreamRunner: NSObject, URLSessionDataDelegate {
        private static let maxFrameBytes = 16 * 1024 * 1024
        private let emitter: StreamEmitter
        private let slot: StreamSlot
        private var session: URLSession?
        private var task: URLSessionDataTask?
        private var buffer = Data()
        private var eventName = ""
        private var dataLines: [String] = []
        private var frameBytes = 0
        private var terminalError: String?

        init(emitter: StreamEmitter, slot: StreamSlot) {
            self.emitter = emitter
            self.slot = slot
        }

        func start(origin: String, path: String, token: String) {
            guard let base = URL(string: origin),
                  base.scheme == "https",
                  let host = base.host, !host.isEmpty,
                  base.user == nil, base.password == nil,
                  base.path.isEmpty, base.query == nil, base.fragment == nil,
                  path.hasPrefix("/api/"),
                  let url = URL(string: origin + path),
                  url.scheme == "https", url.host == base.host, url.port == base.port else {
                emitter.finish(error: "无效的配对请求")
                return
            }
            var request = URLRequest(url: url)
            request.httpMethod = "GET"
            request.setValue(origin, forHTTPHeaderField: "Origin")
            request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
            if !token.isEmpty {
                request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
            }
            let config = URLSessionConfiguration.ephemeral
            config.timeoutIntervalForRequest = 35
            config.requestCachePolicy = .reloadIgnoringLocalAndRemoteCacheData
            let queue = OperationQueue()
            queue.maxConcurrentOperationCount = 1
            let session = URLSession(configuration: config, delegate: self, delegateQueue: queue)
            let task = session.dataTask(with: request)
            self.session = session
            self.task = task
            slot.attach { [weak task, weak session] in
                task?.cancel()
                session?.invalidateAndCancel()
            }
            if slot.isClosed {
                self.task = nil
                self.session = nil
                session.invalidateAndCancel()
                emitter.finish()
                return
            }
            task.resume()
        }

        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
            completionHandler(nil)
        }

        func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse, completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
            guard let http = response as? HTTPURLResponse else {
                terminalError = "无效的事件流响应"
                completionHandler(.cancel)
                return
            }
            emitter.sendOpen(http.statusCode)
            if http.statusCode != 200 {
                terminalError = ""
                completionHandler(.cancel)
                return
            }
            let contentType = (http.value(forHTTPHeaderField: "Content-Type") ?? "")
                .split(separator: ";").first?.trimmingCharacters(in: .whitespaces).lowercased() ?? ""
            if contentType != "text/event-stream" {
                terminalError = "无效的事件流响应"
                completionHandler(.cancel)
                return
            }
            completionHandler(.allow)
        }

        func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
            buffer.append(data)
            while let newline = buffer.firstIndex(of: 0x0A) {
                let lineData = buffer[..<newline]
                buffer.removeSubrange(...newline)
                var line = String(decoding: lineData, as: UTF8.self)
                if line.hasSuffix("\r") {
                    line.removeLast()
                }
                if line.isEmpty {
                    if !dataLines.isEmpty {
                        emitter.sendEvent(eventName, data: dataLines.joined(separator: "\n"))
                    }
                    eventName = ""
                    dataLines.removeAll(keepingCapacity: true)
                    frameBytes = 0
                    continue
                }
                if line.hasPrefix(":") {
                    continue
                }
                let field: String
                var value: String
                if let colon = line.firstIndex(of: ":") {
                    field = String(line[..<colon])
                    value = String(line[line.index(after: colon)...])
                    if value.hasPrefix(" ") {
                        value.removeFirst()
                    }
                } else {
                    field = line
                    value = ""
                }
                if field == "event" {
                    eventName = value
                } else if field == "data" {
                    frameBytes += value.utf8.count + 1
                    if frameBytes > Self.maxFrameBytes {
                        terminalError = "事件流帧过大"
                        dataTask.cancel()
                        return
                    }
                    dataLines.append(value)
                }
            }
        }

        func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
            self.task = nil
            self.session = nil
            session.finishTasksAndInvalidate()
            if slot.isClosed {
                emitter.finish()
                return
            }
            if let terminalError {
                emitter.finish(error: terminalError.isEmpty ? nil : terminalError)
                return
            }
            if let nsError = error as NSError?, nsError.domain == NSURLErrorDomain && nsError.code == NSURLErrorTimedOut {
                emitter.finish(error: "连接超时")
                return
            }
            emitter.finish(error: error?.localizedDescription ?? "事件流已断开")
        }
    }

    private func registerStream(id: String, slot: StreamSlot) {
        streamLock.lock()
        let old = streams.updateValue(slot, forKey: id)
        streamLock.unlock()
        old?.close()
    }

    private func removeStream(id: String, slot: StreamSlot) {
        streamLock.lock()
        if streams[id] === slot {
            streams.removeValue(forKey: id)
        }
        streamLock.unlock()
    }

    private func closeAllStreams() {
        streamLock.lock()
        let active = Array(streams.values)
        streams.removeAll()
        streamLock.unlock()
        for slot in active {
            slot.close()
        }
    }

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
            closeAllStreams()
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

    @objc func openStream(_ call: CAPPluginCall) {
        let id = call.getString("id") ?? ""
        let origin = call.getString("origin") ?? ""
        let pin = call.getString("pin") ?? ""
        let route = call.getString("tailcat") ?? ""
        let path = call.getString("path") ?? ""
        let token = call.getString("token") ?? ""
        guard !id.isEmpty, !origin.isEmpty, !path.isEmpty else {
            call.reject("无效的事件流请求")
            return
        }
        call.keepAlive = true
        let slot = StreamSlot()
        registerStream(id: id, slot: slot)
        let emitter = StreamEmitter(id: id, call: call, plugin: self, slot: slot)

        if pin == "system" {
            let runner = SystemStreamRunner(emitter: emitter, slot: slot)
            runner.start(origin: origin, path: path, token: token)
            return
        }

        let listener = ChatlinkStreamBridge(emitter: emitter)
        DispatchQueue.global(qos: .userInitiated).async { [transport] in
            if slot.isClosed {
                emitter.finish()
                return
            }
            do {
                let handle = try transport.openStream(origin, pin: pin, route: route, path: path, token: token, listener: listener)
                slot.attach {
                    handle.close()
                }
            } catch {
                if error.localizedDescription == "PIN_VALIDATION" {
                    emitter.finish(error: "无法验证主机证书或公钥，请核对电脑后重新扫码。", code: "PIN_VALIDATION")
                } else {
                    emitter.finish(error: error.localizedDescription)
                }
            }
        }
    }

    @objc func closeStream(_ call: CAPPluginCall) {
        let id = call.getString("id") ?? ""
        if !id.isEmpty {
            streamLock.lock()
            let slot = streams.removeValue(forKey: id)
            streamLock.unlock()
            slot?.close()
        }
        call.resolve()
    }

    deinit {
        closeAllStreams()
        transport.close()
    }
}
