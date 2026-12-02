package dev.bussanq.bqbot.mobile;

import java.security.GeneralSecurityException;
import java.security.KeyStore;
import java.security.MessageDigest;
import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

/** Validates the TLS chain against only the LAN authority identified in the scanned offer. */
final class PinnedTrustManager implements X509TrustManager {
    private final byte[] pin;

    PinnedTrustManager(byte[] pin) {
        this.pin = pin.clone();
    }

    @Override
    public void checkServerTrusted(X509Certificate[] chain, String authType) throws CertificateException {
        if (chain == null || chain.length < 2) throw new CertificateException("Missing LAN authority");
        X509Certificate authority = chain[chain.length - 1];
        try {
            byte[] hash = MessageDigest.getInstance("SHA-256").digest(authority.getPublicKey().getEncoded());
            if (authority.getBasicConstraints() < 0 || !MessageDigest.isEqual(hash, pin)) {
                throw new CertificateException("LAN authority key does not match");
            }
            authority.checkValidity();
            KeyStore anchors = KeyStore.getInstance(KeyStore.getDefaultType());
            anchors.load(null, null);
            anchors.setCertificateEntry("paired-host", authority);
            TrustManagerFactory factory = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
            factory.init(anchors);
            for (TrustManager manager : factory.getTrustManagers()) {
                if (manager instanceof X509TrustManager) {
                    ((X509TrustManager) manager).checkServerTrusted(chain, authType);
                    return;
                }
            }
            throw new CertificateException("No platform trust manager");
        } catch (GeneralSecurityException | java.io.IOException e) {
            throw new CertificateException("Cannot verify the paired host", e);
        }
    }

    @Override
    public void checkClientTrusted(X509Certificate[] chain, String authType) throws CertificateException {
        throw new CertificateException("Client authentication is unsupported");
    }

    @Override
    public X509Certificate[] getAcceptedIssuers() {
        return new X509Certificate[0];
    }
}
