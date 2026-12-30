import AVFoundation
import Mesh
import Network

@MainActor public final class StreamPlayer {
    private var observer: Any?
    private let watcher: NetworkWatcher
    public let player: AVPlayer
    public let layer: AVPlayerLayer
    public let session: MeshSession
    /// Pass sharing: true only after the viewer agreed. Sharing uses upload traffic
    /// and shows the IP address to other viewers of the channel.
    public init(address: String, sharing: Bool, stun: String = "") throws {
        var error: NSError?
        try MeshChannel.configure()
        guard let engine = MeshOpenWithSharing(address, stun, sharing, &error) else {
            throw error ?? NSError(domain: "StreamMesh", code: 1)
        }
        session = engine
        guard let endpoint = URL(string: engine.url()) else {
            engine.stop()
            throw URLError(.badURL)
        }
        let item = AVPlayerItem(url: endpoint)
        let steady = Double(MeshBufferSeconds())
        item.preferredForwardBufferDuration = min(3, steady)
        player = AVPlayer(playerItem: item)
        player.automaticallyWaitsToMinimizeStalling = true
        layer = AVPlayerLayer(player: player)
        observer = player.addBoundaryTimeObserver(forTimes: [NSValue(time: CMTime(seconds: 2, preferredTimescale: 600))], queue: .main) { [weak item] in
            item?.preferredForwardBufferDuration = steady
        }
        watcher = NetworkWatcher(session: engine)
    }
    public func play() { player.play() }
    public func pause() { player.pause() }
    /// Stops sharing for the rest of this session. Playback goes on.
    public func fallback() { session.fallback() }
    public func stop() {
        watcher.cancel()
        player.pause()
        player.replaceCurrentItem(with: nil)
        layer.removeFromSuperlayer()
        session.stop()
    }
    deinit { watcher.cancel(); if let observer { player.removeTimeObserver(observer) }; session.stop() }
}

/// Tells the engine when the device moves to another network. Playback goes on
/// there with the same local address.
final class NetworkWatcher: @unchecked Sendable {
    private let monitor = NWPathMonitor()
    private let session: MeshSession
    private var current: String?   // used on the monitor queue only
    init(session: MeshSession) {
        self.session = session
        monitor.pathUpdateHandler = { [weak self] path in self?.update(path) }
        monitor.start(queue: DispatchQueue(label: "streammesh.network"))
    }
    private func update(_ path: NWPath) {
        guard path.status == .satisfied, let name = path.availableInterfaces.first?.name else { return }
        if let current, current != name { session.networkChanged() }
        current = name
    }
    func cancel() { monitor.cancel() }
}
