import Capacitor
import UIKit
import WebKit

final class ChatViewController: CAPBridgeViewController {
    private var recovery: WebContentRecovery?
    private var backdropObservation: NSKeyValueObservation?

    override func capacitorDidLoad() {
        super.capacitorDidLoad()
        bridge?.registerPluginInstance(PinnedHttpPlugin())
        guard let webView else { return }

        // UIKit moves the whole chat viewport with the docked keyboard.
        // Web content remains responsible for its own safe-area padding.
        let container = UIView()
        // Let the page background show through the keyboard and the resizing viewport.
        webView.backgroundColor = .clear
        webView.scrollView.backgroundColor = .clear
        backdropObservation = webView.observe(\.underPageBackgroundColor, options: [.initial]) { [weak container] webView, _ in
            container?.backgroundColor = webView.underPageBackgroundColor
        }
        view = container
        container.addSubview(webView)
        webView.translatesAutoresizingMaskIntoConstraints = false
        let keyboard = container.keyboardLayoutGuide
        if #available(iOS 17.0, *) {
            keyboard.usesBottomSafeArea = false
        }
        NSLayoutConstraint.activate([
            webView.leadingAnchor.constraint(equalTo: container.leadingAnchor),
            webView.trailingAnchor.constraint(equalTo: container.trailingAnchor),
            webView.topAnchor.constraint(equalTo: container.topAnchor),
            webView.bottomAnchor.constraint(equalTo: keyboard.topAnchor)
        ])

        // WKWebView holds its navigation delegate weakly.
        if let capacitor = webView.navigationDelegate {
            // A failed simulator run must stop instead of creating a series of crash reports.
            #if targetEnvironment(simulator)
            let automaticReload = false
            #else
            let automaticReload = true
            #endif
            let handler = WebContentRecovery(forwardingTo: capacitor, automaticReload: automaticReload) { [weak self] in
                self?.showReloadButton()
            }
            recovery = handler
            webView.navigationDelegate = handler
        }
    }

    private func showReloadButton() {
        guard let webView, !webView.isHidden else { return }
        webView.isHidden = true
        var config = UIButton.Configuration.tinted()
        config.baseForegroundColor = UIColor { traits in
            traits.userInterfaceStyle == .dark
                ? UIColor(red: 0.47, green: 0.87, blue: 0.71, alpha: 1)
                : UIColor(red: 0.03, green: 0.45, blue: 0.33, alpha: 1)
        }
        config.baseBackgroundColor = config.baseForegroundColor
        config.title = "重新加载"
        config.subtitle = "页面已停止运行"
        config.image = UIImage(systemName: "arrow.clockwise")
        config.imagePadding = 12
        config.buttonSize = .large
        let button = UIButton(configuration: config)
        button.translatesAutoresizingMaskIntoConstraints = false
        button.addAction(UIAction { [weak self, weak button] _ in
            button?.removeFromSuperview()
            self?.webView?.isHidden = false
            self?.loadWebView()
        }, for: .touchUpInside)
        view.addSubview(button)
        NSLayoutConstraint.activate([
            button.centerXAnchor.constraint(equalTo: view.safeAreaLayoutGuide.centerXAnchor),
            button.centerYAnchor.constraint(equalTo: view.safeAreaLayoutGuide.centerYAnchor),
            button.widthAnchor.constraint(lessThanOrEqualTo: view.safeAreaLayoutGuide.widthAnchor, constant: -32)
        ])
        UIAccessibility.post(notification: .screenChanged, argument: button)
    }
}
