package streammesh;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.net.Uri;
import org.json.JSONObject;

public final class UpdatePolicy {
    private UpdatePolicy() {}
    /** Call on a worker thread after configuring the install identity. */
    public static JSONObject fetch(String subscription) throws Exception {
        return new JSONObject(mesh.Mesh.clientPolicy(subscription));
    }
    /** Call on the UI thread. Return true to keep playback closed. */
    public static boolean presentIfRequired(Activity host, JSONObject rule, long build) {
        if(!rule.optBoolean("Force") || build >= rule.optLong("Minimum")) return false;
        String message=rule.optString("Notice","");
        Uri url=Uri.parse(rule.optString("URL",""));
        AlertDialog.Builder prompt=new AlertDialog.Builder(host).setTitle("需要更新")
            .setMessage(message.isEmpty()?"请更新应用后继续观看。":message)
            .setNegativeButton("返回",null);
        if("https".equals(url.getScheme())) prompt.setPositiveButton("前往更新",(dialog,which)->{
            try { host.startActivity(new Intent(Intent.ACTION_VIEW,url)); }
            catch(android.content.ActivityNotFoundException ignored) {
                android.widget.Toast.makeText(host,"无法打开更新地址",android.widget.Toast.LENGTH_LONG).show();
            }
        });
        prompt.show();
        return true;
    }
}
