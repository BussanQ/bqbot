import CryptoKit
import Foundation
import Security

// Each session is restricted to one origin and the LAN authority scanned on the desktop.
final class PinnedSession: NSObject, URLSessionTaskDelegate {
    let origin: URL
    let pin: String

    init(origin: URL, pin: String) {
        self.origin = origin
        self.pin = pin
    }

    func makeSession() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.httpShouldSetCookies = false
        config.httpCookieStorage = nil
        config.urlCredentialStorage = nil
        config.urlCache = nil
        config.timeoutIntervalForRequest = 45
        config.timeoutIntervalForResource = 60
        return URLSession(configuration: config, delegate: self, delegateQueue: nil)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        let space = challenge.protectionSpace
        let brackets = CharacterSet(charactersIn: "[]")
        let host = space.host.trimmingCharacters(in: brackets)
        guard space.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              host == origin.host?.trimmingCharacters(in: brackets), space.port == (origin.port ?? 443),
              let trust = space.serverTrust, Self.accepts(trust, host: host, pin: pin) else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }

    static func accepts(_ trust: SecTrust, host: String, pin: String) -> Bool {
        SecTrustSetNetworkFetchAllowed(trust, false)
        guard let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate],
              chain.count >= 2, let authority = chain.last,
              let key = SecCertificateCopyKey(authority),
              let rawKey = SecKeyCopyExternalRepresentation(key, nil) as Data?,
              let publicKey = try? P256.Signing.PublicKey(x963Representation: rawKey),
              pin == "sha256/" + Data(SHA256.hash(data: publicKey.derRepresentation)).base64EncodedString()
        else { return false }

        // Rebuild trust with the scanned key's certificate as the only anchor.
        // Security.framework still checks the chain, hostname, validity and TLS usage.
        var verified: SecTrust?
        guard SecTrustCreateWithCertificates(chain as CFArray, SecPolicyCreateSSL(true, host as CFString), &verified) == errSecSuccess,
              let verified,
              SecTrustSetNetworkFetchAllowed(verified, false) == errSecSuccess,
              SecTrustSetAnchorCertificates(verified, [authority] as CFArray) == errSecSuccess,
              SecTrustSetAnchorCertificatesOnly(verified, true) == errSecSuccess
        else { return false }
        return SecTrustEvaluateWithError(verified, nil)
    }
}
