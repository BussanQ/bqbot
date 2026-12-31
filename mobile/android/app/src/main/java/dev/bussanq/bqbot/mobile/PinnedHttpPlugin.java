package dev.bussanq.bqbot.mobile;

import chatlink.Reply;
import chatlink.StreamHandle;
import chatlink.StreamListener;
import chatlink.Transport;
import com.getcapacitor.JSObject;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.CapacitorPlugin;
import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicBoolean;
import javax.net.ssl.HttpsURLConnection;

@CapacitorPlugin(name = "PinnedHttp")
public class PinnedHttpPlugin extends Plugin {
    private static final int MAX_STREAM_FRAME_BYTES = 16 * 1024 * 1024;
    private final Transport transport = new Transport();
    private final ExecutorService network = Executors.newFixedThreadPool(4);
    private final ExecutorService streamPool = Executors.newCachedThreadPool();
    private final ConcurrentHashMap<String, StreamSlot> streams = new ConcurrentHashMap<>();

    private static final class StreamSlot {
        private boolean closed = false;
        private Runnable cancelFn = null;

        synchronized boolean isClosed() {
            return closed;
        }

        void attach(Runnable fn) {
            boolean alreadyClosed;
            synchronized (this) {
                alreadyClosed = closed;
                if (!alreadyClosed) {
                    cancelFn = fn;
                }
            }
            if (alreadyClosed) {
                fn.run();
            }
        }

        void close() {
            Runnable fn;
            synchronized (this) {
                closed = true;
                fn = cancelFn;
                cancelFn = null;
            }
            if (fn != null) {
                fn.run();
            }
        }
    }

    private final class StreamEmitter {
        private final String id;
        private final PluginCall call;
        private final StreamSlot slot;
        private final AtomicBoolean finished = new AtomicBoolean(false);

        StreamEmitter(String id, PluginCall call, StreamSlot slot) {
            this.id = id;
            this.call = call;
            this.slot = slot;
        }

        void sendOpen(int status) {
            if (finished.get()) return;
            JSObject payload = new JSObject();
            payload.put("id", id);
            payload.put("kind", "open");
            payload.put("status", status);
            call.resolve(payload);
        }

        void sendEvent(String event, String data) {
            if (finished.get()) return;
            JSObject payload = new JSObject();
            payload.put("id", id);
            payload.put("kind", "event");
            payload.put("event", event != null ? event : "");
            payload.put("data", data != null ? data : "");
            call.resolve(payload);
        }

        void finish(String error, String code) {
            if (!finished.compareAndSet(false, true)) return;
            streams.remove(id, slot);
            JSObject payload = new JSObject();
            payload.put("id", id);
            payload.put("kind", "close");
            if (error != null && !error.isEmpty()) {
                payload.put("error", error);
            }
            if (code != null && !code.isEmpty()) {
                payload.put("code", code);
            }
            call.setKeepAlive(false);
            call.resolve(payload);
            call.release(getBridge());
        }
    }

    private void closeAllStreams() {
        List<StreamSlot> active = new ArrayList<>(streams.values());
        streams.clear();
        for (StreamSlot slot : active) {
            slot.close();
        }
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
            closeAllStreams();
            transport.close();
            call.resolve();
        } catch (GeneralSecurityException | IOException e) {
            call.reject("保存设备配对凭据失败。");
        }
    }

    @PluginMethod
    public void request(PluginCall call) {
        network.execute(() -> {
            try {
                Reply reply = transport.request(call.getString("origin", ""), call.getString("pin", ""),
                    call.getString("tailcat", ""), call.getString("path", ""), call.getString("token", ""),
                    call.getString("body", ""), call.getString("etag", ""));
                JSObject result = new JSObject();
                result.put("status", reply.getStatus());
                result.put("text", reply.getText());
                result.put("etag", reply.getEtag());
                call.resolve(result);
            } catch (Exception e) {
                if ("PIN_VALIDATION".equals(e.getMessage())) {
                    call.reject("无法验证主机证书或公钥，请核对电脑后重新扫码。", "PIN_VALIDATION");
                } else {
                    call.reject(e.getMessage());
                }
            }
        });
    }

    @PluginMethod(returnType = PluginMethod.RETURN_CALLBACK)
    public void openStream(PluginCall call) {
        String id = call.getString("id", "");
        String origin = call.getString("origin", "");
        String pin = call.getString("pin", "");
        String route = call.getString("tailcat", "");
        String path = call.getString("path", "");
        String token = call.getString("token", "");
        if (id.isEmpty() || origin.isEmpty() || path.isEmpty()) {
            call.reject("无效的事件流请求");
            return;
        }
        call.setKeepAlive(true);
        StreamSlot slot = new StreamSlot();
        StreamSlot old = streams.put(id, slot);
        if (old != null) {
            old.close();
        }
        StreamEmitter emitter = new StreamEmitter(id, call, slot);

        if ("system".equals(pin)) {
            streamPool.execute(() -> runSystemStream(origin, path, token, slot, emitter));
            return;
        }

        streamPool.execute(() -> {
            if (slot.isClosed()) {
                emitter.finish(null, null);
                return;
            }
            try {
                StreamHandle handle = transport.openStream(origin, pin, route, path, token, new StreamListener() {
                    @Override
                    public void onOpen(long status) {
                        emitter.sendOpen((int) status);
                    }

                    @Override
                    public void onEvent(String event, String data) {
                        emitter.sendEvent(event, data);
                    }

                    @Override
                    public void onClose(String errMsg) {
                        if ("PIN_VALIDATION".equals(errMsg)) {
                            emitter.finish("无法验证主机证书或公钥，请核对电脑后重新扫码。", "PIN_VALIDATION");
                        } else {
                            emitter.finish(errMsg, null);
                        }
                    }
                });
                slot.attach(handle::close);
            } catch (Exception e) {
                if ("PIN_VALIDATION".equals(e.getMessage())) {
                    emitter.finish("无法验证主机证书或公钥，请核对电脑后重新扫码。", "PIN_VALIDATION");
                } else {
                    emitter.finish(e.getMessage(), null);
                }
            }
        });
    }

    private void runSystemStream(String origin, String path, String token, StreamSlot slot, StreamEmitter emitter) {
        HttpsURLConnection conn = null;
        try {
            URI base = URI.create(origin);
            String host = base.getHost();
            if (!"https".equals(base.getScheme()) || host == null || host.isEmpty()
                || base.getRawUserInfo() != null
                || (base.getRawPath() != null && !base.getRawPath().isEmpty())
                || base.getRawQuery() != null || base.getRawFragment() != null
                || !path.startsWith("/api/")) {
                emitter.finish("无效的配对请求", null);
                return;
            }
            URI target = URI.create(origin + path);
            if (!"https".equals(target.getScheme()) || !host.equals(target.getHost()) || target.getPort() != base.getPort()) {
                emitter.finish("无效的配对请求", null);
                return;
            }
            URL url = target.toURL();
            conn = (HttpsURLConnection) url.openConnection();
            conn.setRequestMethod("GET");
            conn.setInstanceFollowRedirects(false);
            conn.setConnectTimeout(10000);
            conn.setReadTimeout(35000);
            conn.setRequestProperty("Origin", origin);
            conn.setRequestProperty("Accept", "text/event-stream");
            if (!token.isEmpty()) {
                conn.setRequestProperty("Authorization", "Bearer " + token);
            }
            final HttpsURLConnection activeConn = conn;
            slot.attach(activeConn::disconnect);
            if (slot.isClosed()) {
                emitter.finish(null, null);
                return;
            }
            int status = conn.getResponseCode();
            emitter.sendOpen(status);
            if (status != HttpURLConnection.HTTP_OK) {
                emitter.finish(null, null);
                return;
            }
            String contentType = conn.getContentType();
            String media = contentType == null ? "" : contentType.split(";")[0].trim().toLowerCase();
            if (!"text/event-stream".equals(media)) {
                emitter.finish("无效的事件流响应", null);
                return;
            }
            try (BufferedReader reader = new BufferedReader(new InputStreamReader(conn.getInputStream(), StandardCharsets.UTF_8))) {
                String eventName = "";
                StringBuilder data = new StringBuilder();
                boolean hasData = false;
                String line;
                while ((line = reader.readLine()) != null) {
                    if (slot.isClosed()) {
                        emitter.finish(null, null);
                        return;
                    }
                    if (line.isEmpty()) {
                        if (hasData) {
                            emitter.sendEvent(eventName, data.toString());
                        }
                        eventName = "";
                        data.setLength(0);
                        hasData = false;
                        continue;
                    }
                    if (line.startsWith(":")) {
                        continue;
                    }
                    int colon = line.indexOf(':');
                    String field = colon >= 0 ? line.substring(0, colon) : line;
                    String value = colon >= 0 ? line.substring(colon + 1) : "";
                    if (value.startsWith(" ")) {
                        value = value.substring(1);
                    }
                    if ("event".equals(field)) {
                        eventName = value;
                    } else if ("data".equals(field)) {
                        if (hasData) {
                            data.append('\n');
                        }
                        data.append(value);
                        hasData = true;
                        if (data.length() > MAX_STREAM_FRAME_BYTES) {
                            emitter.finish("事件流帧过大", null);
                            return;
                        }
                    }
                }
            }
            if (slot.isClosed()) {
                emitter.finish(null, null);
            } else {
                emitter.finish("事件流已断开", null);
            }
        } catch (Exception e) {
            if (slot.isClosed()) {
                emitter.finish(null, null);
            } else {
                emitter.finish(e.getMessage() != null ? e.getMessage() : "连接已断开", null);
            }
        } finally {
            if (conn != null) {
                conn.disconnect();
            }
        }
    }

    @PluginMethod
    public void closeStream(PluginCall call) {
        String id = call.getString("id", "");
        if (!id.isEmpty()) {
            StreamSlot slot = streams.remove(id);
            if (slot != null) {
                slot.close();
            }
        }
        call.resolve();
    }

    @Override
    protected void handleOnDestroy() {
        closeAllStreams();
        streamPool.shutdownNow();
        network.shutdownNow();
        transport.close();
        super.handleOnDestroy();
    }
}
