package streammesh;

import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.PackageInfo;
import android.os.Build;
import android.provider.Settings;
import java.security.SecureRandom;
import java.util.Locale;
import org.json.JSONArray;

public final class ChannelList {
    private ChannelList() {}

    /**
     * The device number in rtmp://host:port/DEVICE/0. Show it to the user, the
     * operator of the server authorizes it.
     */
    public static synchronized String deviceID(Context context) {
        go.Seq.setContext(context.getApplicationContext());
        String id = "";
        try {
            id = Settings.Secure.getString(context.getContentResolver(), Settings.Secure.ANDROID_ID);
            id = id == null ? "" : id.trim();
        } catch (Exception ignored) {
        }
        if (!id.isEmpty() && !id.matches("0+")) return id;
        SharedPreferences prefs = context.getSharedPreferences("streammesh", Context.MODE_PRIVATE);
        String saved = prefs.getString("device", "");
        if (saved != null && !saved.isEmpty()) return saved;
        byte[] bytes = new byte[16];
        new SecureRandom().nextBytes(bytes);
        StringBuilder value = new StringBuilder(32);
        for (byte v : bytes) value.append(String.format(Locale.ROOT, "%02x", v & 0xff));
        String code = value.toString();
        prefs.edit().putString("device", code).apply();
        return code;
    }

    /** Must run before any call to mesh.Mesh. Creates the device key once. */
    public static void configure(Context context) throws Exception {
        Context app = context.getApplicationContext();
        String id = deviceID(app);
        DeviceIdentity.install();
        PackageInfo pi = app.getPackageManager().getPackageInfo(app.getPackageName(), 0);
        long build = Build.VERSION.SDK_INT >= 28 ? pi.getLongVersionCode() : pi.versionCode;
        mesh.Mesh.configureDevice("android", id, Build.MODEL, build);
    }

    /** Loads the catalog rtmp://host:port/device/0. Call on a background thread. */
    public static JSONArray load(Context context, String subscription) throws Exception {
        configure(context);
        return new JSONArray(mesh.Mesh.fetchChannels(subscription));
    }
}
