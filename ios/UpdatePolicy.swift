import Foundation
import Mesh
import UIKit

public struct MeshUpdatePolicy: Decodable, Sendable {
    public let Minimum, Latest, Buffer, Timeout, Upload: Int
    public let Force, Sharing: Bool
    public let URL, Notice: String

    /// Call after configuring the install identity, including after HTTP 426.
    public static func fetch(_ subscription: String) async throws -> Self {
        try await Task.detached {
            var error: NSError?
            let text = MeshClientPolicy(subscription, &error)
            if let error { throw error }
            return try JSONDecoder().decode(Self.self, from: Data(text.utf8))
        }.value
    }

    @MainActor public func presentIfRequired(from host: UIViewController, build: Int) -> Bool {
        guard Force && build < Minimum else { return false }
        let alert = UIAlertController(title: "需要更新", message: Notice.isEmpty ? "请更新应用后继续观看。" : Notice, preferredStyle: .alert)
        if let url = Foundation.URL(string: URL), url.scheme == "https" {
            alert.addAction(UIAlertAction(title: "前往更新", style: .default) { _ in UIApplication.shared.open(url) })
        }
        alert.addAction(UIAlertAction(title: "返回", style: .cancel))
        host.present(alert, animated: true)
        return true
    }
}
