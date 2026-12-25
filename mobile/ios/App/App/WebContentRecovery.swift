import WebKit

// Keep Capacitor's navigation policies, authentication and plugin callbacks.
// Its default process-termination handler unconditionally calls reload().
final class WebContentRecovery: NSObject, WKNavigationDelegate {
    private let capacitor: WKNavigationDelegate
    private let automaticReload: Bool
    private let uptime: () -> TimeInterval
    private let pause: () -> Void
    private var finishedAt: TimeInterval?
    private var retried = false

    init(
        forwardingTo capacitor: WKNavigationDelegate,
        automaticReload: Bool,
        uptime: @escaping () -> TimeInterval = { ProcessInfo.processInfo.systemUptime },
        pause: @escaping () -> Void
    ) {
        self.capacitor = capacitor
        self.automaticReload = automaticReload
        self.uptime = uptime
        self.pause = pause
    }

    override func responds(to selector: Selector!) -> Bool {
        super.responds(to: selector) || capacitor.responds(to: selector)
    }

    override func forwardingTarget(for selector: Selector!) -> Any? {
        capacitor.responds(to: selector) ? capacitor : super.forwardingTarget(for: selector)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        capacitor.webView?(webView, didFinish: navigation)
        finishedAt = uptime()
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        // A crash before didFinish never earns another retry, even if the
        // failed navigation took a long time. Only a stable load resets it.
        if let finishedAt, uptime() - finishedAt >= 30 {
            retried = false
        }
        finishedAt = nil
        if automaticReload, !retried, let retry = capacitor.webViewWebContentProcessDidTerminate {
            retried = true
            retry(webView)
        } else {
            pause()
        }
    }
}
