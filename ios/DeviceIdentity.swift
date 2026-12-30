import Foundation
import Security
import Mesh

public final class DeviceIdentity: NSObject, MeshDeviceSignerProtocol {
    private static let lock = NSLock()
    private static var fingerprint: String?
    private let key: SecKey
    private init(_ k: SecKey) { key = k; super.init() }

    public static func install() throws -> String {
        lock.lock()
        defer { lock.unlock() }
        if let fingerprint = fingerprint { return fingerprint }
        let tag = Data("streammesh.install.p256".utf8)
        let query: [String:Any] = [
            kSecClass as String:kSecClassKey,
            kSecAttrApplicationTag as String:tag,
            kSecAttrKeyClass as String:kSecAttrKeyClassPrivate,
            kSecAttrKeyType as String:kSecAttrKeyTypeECSECPrimeRandom,
            kSecReturnRef as String:true]
        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        let key: SecKey
        if status == errSecSuccess, let item = item { key = item as! SecKey }
        else if status == errSecItemNotFound {
            let attrs: [String:Any] = [
                kSecAttrKeyType as String:kSecAttrKeyTypeECSECPrimeRandom,
                kSecAttrKeySizeInBits as String:256,
                kSecPrivateKeyAttrs as String:[
                    kSecAttrIsPermanent as String:true,
                    kSecAttrApplicationTag as String:tag,
                    kSecAttrAccessible as String:kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly]]
            var error: Unmanaged<CFError>?
            guard let k=SecKeyCreateRandomKey(attrs as CFDictionary,&error) else {
                throw error?.takeRetainedValue() as Error? ?? NSError(domain:"StreamMesh",code:19)
            }
            key = k
        } else { throw NSError(domain:NSOSStatusErrorDomain,code:Int(status)) }
        var error: NSError?
        let value = MeshInstallSigner(DeviceIdentity(key), &error)
        if let error = error { throw error }
        fingerprint = value
        return value
    }
    public func publicBytes() -> Data? {
        guard let pub = SecKeyCopyPublicKey(key) else { return nil }
        return SecKeyCopyExternalRepresentation(pub,nil) as Data?
    }
    public func signMessage(_ data: Data?) -> Data? {
        guard let data = data else { return nil }
        return SecKeyCreateSignature(key,.ecdsaSignatureMessageX962SHA256,data as CFData,nil) as Data?
    }
}

/// Small values that survive a reinstall, on this device only.
enum MeshKeychain {
    private static func query(_ account: String) -> [String: Any] {
        [kSecClass as String:kSecClassGenericPassword,
         kSecAttrService as String:"streammesh.local",
         kSecAttrAccount as String:account]
    }
    static func get(_ account: String) -> String? {
        var q = query(account)
        q[kSecReturnData as String] = true
        var result: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &result) == errSecSuccess,
              let data = result as? Data else { return nil }
        return String(data:data,encoding:.utf8)
    }
    @discardableResult static func put(_ account: String, _ value: String) -> Bool {
        var q = query(account)
        let values = [kSecValueData as String:Data(value.utf8)]
        let status = SecItemUpdate(q as CFDictionary, values as CFDictionary)
        if status != errSecItemNotFound { return status == errSecSuccess }
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        q[kSecValueData as String] = Data(value.utf8)
        return SecItemAdd(q as CFDictionary,nil) == errSecSuccess
    }
}
