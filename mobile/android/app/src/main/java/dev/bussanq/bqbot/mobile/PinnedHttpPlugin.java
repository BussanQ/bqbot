package dev.bussanq.bqbot.mobile;

import android.util.Base64;
import com.getcapacitor.JSObject;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.CapacitorPlugin;
import java.io.IOException;
import java.security.GeneralSecurityException;
import java.security.cert.CertificateException;
import java.util.concurrent.TimeUnit;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLPeerUnverifiedException;
import javax.net.ssl.TrustManager;
import okhttp3.Call;
import okhttp3.Callback;
import okhttp3.HttpUrl;
import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;

@CapacitorPlugin(name = "PinnedHttp")
public class PinnedHttpPlugin extends Plugin {
    private OkHttpClient client;
    private String clientOrigin;
    private String clientPin;

    private synchronized OkHttpClient clientFor(String origin, String pin) throws GeneralSecurityException {
        if (origin.equals(clientOrigin) && pin.equals(clientPin)) return client;
        if (!pin.startsWith("sha256/")) throw new IllegalArgumentException();
        byte[] hash = Base64.decode(pin.substring(7), Base64.NO_WRAP);
        if (hash.length != 32) throw new IllegalArgumentException();
        PinnedTrustManager trust = new PinnedTrustManager(hash);
        SSLContext tls = SSLContext.getInstance("TLS");
        tls.init(null, new TrustManager[]{trust}, null);
        // OkHttp keeps its standard hostname verifier. This client uses no shared cookie jar.
        OkHttpClient next = new OkHttpClient.Builder().sslSocketFactory(tls.getSocketFactory(), trust)
            .followRedirects(false).followSslRedirects(false).retryOnConnectionFailure(false)
            .connectTimeout(10, TimeUnit.SECONDS).readTimeout(45, TimeUnit.SECONDS)
            .callTimeout(60, TimeUnit.SECONDS).build();
        if (client != null) client.connectionPool().evictAll();
        clientOrigin = origin;
        clientPin = pin;
        client = next;
        return next;
    }

    private static boolean isTrustFailure(IOException error) {
        for (Throwable cause = error; cause != null; cause = cause.getCause()) {
            if (cause instanceof CertificateException || cause instanceof SSLPeerUnverifiedException) return true;
        }
        return false;
    }

    @PluginMethod
    public void readPairing(PluginCall call) {
        try {
            JSObject result = new JSObject();
            result.put("record", new PairedHostStore(getContext()).read());
            call.resolve(result);
        } catch (GeneralSecurityException | IOException e) {
            call.reject("无法读取此设备的配对凭据。");
        }
    }

    @PluginMethod
    public void savePairing(PluginCall call) {
        String record = call.getString("record");
        if (record == null) { call.reject("缺少配对凭据。"); return; }
        try {
            new PairedHostStore(getContext()).save(record);
            call.resolve();
        } catch (GeneralSecurityException | IOException e) {
            call.reject("保存设备配对凭据失败。");
        }
    }

    @PluginMethod
    public void request(PluginCall call) {
        String origin = call.getString("origin", "");
        String path = call.getString("path", "");
        String pin = call.getString("pin", "");
        HttpUrl base = HttpUrl.parse(origin);
        if (base == null || !base.isHttps() || !base.toString().equals(origin + "/")
            || !base.username().isEmpty() || !base.password().isEmpty()
            || !base.encodedPath().equals("/") || base.encodedQuery() != null || base.encodedFragment() != null
            || !(path.equals("/pair") || path.equals("/logout") || path.startsWith("/api/"))) {
            call.reject("无效的配对地址。");
            return;
        }
        try {
            Request.Builder request = new Request.Builder().url(origin + path).header("Origin", origin);
            String body = call.getString("body");
            if (body != null) request.post(RequestBody.create(body, MediaType.get("application/json")));
            String token = call.getString("token");
            if (token != null) request.header("Authorization", "Bearer " + token);
            String etag = call.getString("etag");
            if (etag != null) request.header("If-None-Match", etag);
            clientFor(origin, pin).newCall(request.build()).enqueue(new Callback() {
                @Override
                public void onFailure(Call networkCall, IOException e) {
                    if (isTrustFailure(e)) {
                        call.reject("无法验证主机证书或公钥，请核对电脑后重新扫码。", "PIN_VALIDATION");
                    } else {
                        call.reject("无法连接到配对主机。");
                    }
                }

                @Override
                public void onResponse(Call networkCall, Response response) {
                    try (Response closed = response) {
                        JSObject result = new JSObject();
                        result.put("status", closed.code());
                        result.put("etag", closed.header("ETag", ""));
                        result.put("text", closed.body().string());
                        call.resolve(result);
                    } catch (IOException e) {
                        call.reject("读取主机响应失败。");
                    }
                }
            });
        } catch (GeneralSecurityException | IllegalArgumentException e) {
            call.reject("无效的配对地址或公钥指纹。");
        }
    }
}
