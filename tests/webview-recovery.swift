// Run on macOS against the app's actual WKNavigationDelegate, without loading a page.
import WebKit

private final class NavigationSpy: NSObject, WKNavigationDelegate {
    var starts = 0
    var finishes = 0
    var reloads = 0

    func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
        starts += 1
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        finishes += 1
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        reloads += 1
    }
}

@main
struct WebContentRecoveryTests {
    @MainActor
    static func main() {
        let webView = WKWebView(frame: .zero)
        let spy = NavigationSpy()
        var pauses = 0
        var time: TimeInterval = 0
        let device: WKNavigationDelegate = WebContentRecovery(
            forwardingTo: spy, automaticReload: true, uptime: { time }
        ) { pauses += 1 }

        device.webView?(webView, didStartProvisionalNavigation: nil)
        device.webView?(webView, didFinish: nil)
        precondition(spy.starts == 1 && spy.finishes == 1, "Navigation callbacks must reach Capacitor")

        device.webViewWebContentProcessDidTerminate?(webView)
        precondition(spy.reloads == 1 && pauses == 0)
        time = 90
        device.webViewWebContentProcessDidTerminate?(webView)
        precondition(spy.reloads == 1 && pauses == 1, "A failed reload must not cause another reload")

        device.webView?(webView, didFinish: nil)
        time += 29
        device.webViewWebContentProcessDidTerminate?(webView)
        precondition(spy.reloads == 1 && pauses == 2)
        device.webView?(webView, didFinish: nil)
        time += 30
        device.webViewWebContentProcessDidTerminate?(webView)
        precondition(spy.reloads == 2 && pauses == 2, "A stable page restores one automatic reload")

        let simulator = WebContentRecovery(forwardingTo: spy, automaticReload: false) { pauses += 1 }
        simulator.webViewWebContentProcessDidTerminate(webView)
        precondition(spy.reloads == 2 && pauses == 3, "Simulator must stop on the first failure")
        print("WebContent recovery tests passed")
    }
}
