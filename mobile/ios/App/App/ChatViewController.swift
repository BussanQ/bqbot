import Capacitor
import UIKit

final class ChatViewController: CAPBridgeViewController {
    override func capacitorDidLoad() {
        super.capacitorDidLoad()
        bridge?.registerPluginInstance(PinnedHttpPlugin())
        guard let webView else { return }

        // UIKit moves the whole chat viewport with the docked keyboard.
        // Web content remains responsible for its own safe-area padding.
        let container = UIView()
        container.backgroundColor = .systemBackground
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
    }
}
