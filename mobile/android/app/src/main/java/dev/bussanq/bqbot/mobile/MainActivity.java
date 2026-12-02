package dev.bussanq.bqbot.mobile;

import android.os.Bundle;
import com.getcapacitor.BridgeActivity;

public class MainActivity extends BridgeActivity {
    @Override
    protected void onCreate(Bundle savedInstanceState) {
        registerPlugin(PinnedHttpPlugin.class);
        super.onCreate(savedInstanceState);
    }
}
