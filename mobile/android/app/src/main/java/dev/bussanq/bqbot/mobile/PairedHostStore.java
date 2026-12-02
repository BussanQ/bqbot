package dev.bussanq.bqbot.mobile;

import android.content.Context;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.AtomicFile;
import java.io.File;
import java.io.FileOutputStream;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.Key;
import java.security.KeyStore;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.spec.GCMParameterSpec;

// Keep the token, pin and origin together. AndroidKeyStore owns the non-exportable key.
final class PairedHostStore {
    private static final String ALIAS = "bqbot.paired-host.v1";
    private static final int IV_BYTES = 12;
    private final AtomicFile file;

    PairedHostStore(Context context) {
        file = new AtomicFile(new File(context.getNoBackupFilesDir(), "paired-host-v1"));
    }

    private Key key(boolean create) throws GeneralSecurityException, IOException {
        KeyStore keys = KeyStore.getInstance("AndroidKeyStore");
        keys.load(null);
        Key existing = keys.getKey(ALIAS, null);
        if (existing != null) return existing;
        if (!create) throw new GeneralSecurityException("Pairing key is missing");
        KeyGenerator generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore");
        generator.init(new KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build());
        return generator.generateKey();
    }

    String read() throws GeneralSecurityException, IOException {
        byte[] data;
        try {
            data = file.readFully();
        } catch (FileNotFoundException missing) {
            return null;
        }
        if (data.length < IV_BYTES + 16) throw new IOException("Invalid pairing record");
        Cipher aes = Cipher.getInstance("AES/GCM/NoPadding");
        aes.init(Cipher.DECRYPT_MODE, key(false), new GCMParameterSpec(128, data, 0, IV_BYTES));
        return new String(aes.doFinal(data, IV_BYTES, data.length - IV_BYTES), StandardCharsets.UTF_8);
    }

    void save(String record) throws GeneralSecurityException, IOException {
        Cipher aes = Cipher.getInstance("AES/GCM/NoPadding");
        aes.init(Cipher.ENCRYPT_MODE, key(true));
        byte[] encrypted = aes.doFinal(record.getBytes(StandardCharsets.UTF_8));
        byte[] iv = aes.getIV();
        if (iv.length != IV_BYTES) throw new GeneralSecurityException("Unexpected GCM IV size");
        FileOutputStream out = file.startWrite();
        try {
            out.write(iv);
            out.write(encrypted);
            file.finishWrite(out);
        } catch (IOException error) {
            file.failWrite(out);
            throw error;
        }
    }
}
