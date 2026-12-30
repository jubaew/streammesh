package streammesh;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.Uri;
import android.widget.VideoView;
import mesh.Mesh;
import mesh.Session;

/** Call from the UI thread. Call stop() before replacing the player. */
public final class StreamPlayer implements AutoCloseable {
    public final Session session;
    private final VideoView view;
    private final ConnectivityManager networks;
    private final ConnectivityManager.NetworkCallback watcher;
    private boolean stopped;

    /**
     * @param sharing pass true only after the viewer agreed: sharing uses upload
     *     traffic and shows the IP address to other viewers of the channel.
     */
    public StreamPlayer(VideoView view, String address, boolean sharing) throws Exception {
        this(view, address, sharing, "");
    }

    /** @param stun usually empty, the server sends its own. */
    public StreamPlayer(VideoView view, String address, boolean sharing, String stun) throws Exception {
        this.view = view;
        Context app = view.getContext().getApplicationContext();
        ChannelList.configure(app);
        final Session engine = Mesh.openWithSharing(address, stun, sharing);
        session = engine;
        networks = (ConnectivityManager) app.getSystemService(Context.CONNECTIVITY_SERVICE);
        // Playback continues on the new network with the same local address.
        watcher = new ConnectivityManager.NetworkCallback() {
            private Network current;
            @Override public void onAvailable(Network network) {
                if (current != null && !current.equals(network)) engine.networkChanged();
                current = network;
            }
        };
        try {
            networks.registerDefaultNetworkCallback(watcher);
            view.setVideoURI(Uri.parse(engine.url()));
        } catch (RuntimeException e) {
            stop();
            throw e;
        }
    }

    public void play() { view.start(); }
    public void pause() { view.pause(); }

    /** Stops sharing for the rest of this session. Playback goes on. */
    public void fallback() { session.fallback(); }

    public void stop() {
        if (stopped) return;
        stopped = true;
        try {
            networks.unregisterNetworkCallback(watcher);
        } catch (RuntimeException ignored) { // was never registered
        }
        try {
            view.stopPlayback();
        } finally {
            session.stop();
        }
    }
    @Override public void close() { stop(); }
}
