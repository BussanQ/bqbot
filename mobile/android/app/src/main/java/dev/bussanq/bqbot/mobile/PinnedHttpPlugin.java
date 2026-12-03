package dev.bussanq.bqbot.mobile;

import chatlink.Reply;
import chatlink.Transport;
import com.getcapacitor.JSObject;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.CapacitorPlugin;
import java.io.IOException;
import java.security.GeneralSecurityException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

@CapacitorPlugin(name = "PinnedHttp")
public class PinnedHttpPlugin extends Plugin {
    private final Transport transport = new Transport();
    private final ExecutorService network = Executors.newFixedThreadPool(4);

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

    @Override
    protected void handleOnDestroy() {
        network.shutdownNow();
        transport.close();
        super.handleOnDestroy();
    }
}
