import Foundation
import Mesh
import UIKit
public struct MeshChannel: Decodable, Sendable {
    public struct Program: Decodable, Sendable {public let Title, Start, Stop: String}
    public let Logo, EPG: String?
    public let Now, Next: Program?
    public let Name: String
    public let Group: String
    public let Address: String
    /// Optional: use the device number of your own system. Call it before the first request.
    @MainActor public static func useMachineCode(_ id: String) throws {
        guard id.range(of:"^[A-Fa-f0-9]{32}$",options:.regularExpression) != nil,
              id.contains(where:{$0 != "0"}), MeshKeychain.put("machine",id) else {
            throw NSError(domain:"StreamMesh",code:22)
        }
        UserDefaults.standard.set(id,forKey:"streammesh.install")
    }
    @MainActor public static func deviceID() -> String {
        if let saved = MeshKeychain.get("machine") { return saved }
        let key = "streammesh.install"
        let id = UserDefaults.standard.string(forKey:key) ??
            UIDevice.current.identifierForVendor?.uuidString.replacingOccurrences(of:"-",with:"").lowercased() ?? ""
        if !id.isEmpty {
            MeshKeychain.put("machine",id)
            UserDefaults.standard.set(id,forKey:key)
        }
        return id
    }
    @MainActor public static func configure() throws {
        let id = deviceID()
        _ = try DeviceIdentity.install()
        let build = Int(Bundle.main.object(forInfoDictionaryKey:"CFBundleVersion") as? String ?? "0") ?? 0
        var setup: NSError?
        MeshConfigureDevice("ios",id,UIDevice.current.model,build,&setup)
        if let setup { throw setup }
    }
    @MainActor public static func load(_ subscription: String) async throws -> [MeshChannel] {
        try configure()
        return try await Task.detached {
            var error: NSError?
            let raw = MeshFetchChannels(subscription, &error)
            if let error = error { throw error }
            return try JSONDecoder().decode([MeshChannel].self, from: Data(raw.utf8))
        }.value
    }
}
