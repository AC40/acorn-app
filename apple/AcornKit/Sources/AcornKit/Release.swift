import CryptoKit
import Foundation

/// Where new versions of Acorn come from: a folder with `VERSION`,
/// `SHA256SUMS`, its signature, the programs and the apps (tools/release.sh
/// makes it). The signature covers all of them through their checksums, also
/// `VERSION`: an old release cannot come back under a new number.
public struct AcornRelease: Sendable {
    public static let standard = URL(string: "https://github.com/AC40/acorn-app/releases/latest/download")!
    public static let source = URL(string: "https://github.com/AC40/acorn-app")!
    /// The guides people read before they have an app that can show them.
    public static let guides = URL(string: "https://github.com/AC40/acorn-app/blob/main/docs/")!

    /// The public keys (Ed25519, base64) that sign releases; one signature is
    /// enough. The same list is in the server's internal/release/signature.go,
    /// which says how a key changes.
    public static let keys = ["O8KqWtTdfbPvlsO2VOd2oFW9FP56+AJmfh3C1iwGeHg="]

    public var folder: URL
    public var keys: [String]
    public init(folder: URL = Self.standard, keys: [String] = Self.keys) {
        self.folder = folder
        self.keys = keys
    }

    /// The folder of this build. `AcornReleaseURL` in the Info.plist changes it,
    /// and `AcornReleaseKey` names the key of whoever signs the releases there.
    /// The page that says what is new in a version.
    public static func notes(of version: String) -> URL { source.appendingPathComponent("releases/tag/v\(version)") }

    public static let current: AcornRelease = {
        func named(_ key: String) -> String? { (Bundle.main.object(forInfoDictionaryKey: key) as? String).flatMap { $0.isEmpty ? nil : $0 } }
        guard let folder = named("AcornReleaseURL").flatMap(URL.init(string:)) else { return AcornRelease() }
        return AcornRelease(folder: folder, keys: named("AcornReleaseKey").map { [$0] } ?? keys)
    }()

    public func latest() async throws -> String { try await signed().version }

    /// The version and the checksums, after a check of who signed them.
    private func signed() async throws -> (version: String, sums: String) {
        let version = try await data("VERSION", limit: 100), sums = try await data("SHA256SUMS", limit: 100_000), signature: Data
        do { signature = try await data("SHA256SUMS.sig", limit: 100) } catch let error as AcornError where error.status == 404 {
            throw AcornError(code: "unsigned_release", message: String(localized: "The new version is not signed, so Acorn does not install it."), hint: String(localized: "Try again later."))
        }
        return (try Self.check(version: version, sums: sums, signature: signature, keys: keys), String(decoding: sums, as: UTF8.self))
    }

    /// The version, when one of the keys signed the checksums and it is the one in them.
    static func check(version: Data, sums: Data, signature: Data, keys: [String]) throws -> String {
        let isSigned = keys.contains { key in
            guard let raw = Data(base64Encoded: key), let key = try? Curve25519.Signing.PublicKey(rawRepresentation: raw) else { return false }
            return key.isValidSignature(signature, for: sums)
        }
        guard isSigned else {
            throw AcornError(code: "release_signature", message: String(localized: "The signature of the new version is wrong, so Acorn does not install it."), hint: String(localized: "Somebody may have changed it. Try again later."))
        }
        let text = String(decoding: version, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        guard parts(text) != nil, SHA256.hash(data: version).map({ String(format: "%02x", $0) }).joined() == checksum(of: "VERSION", in: String(decoding: sums, as: UTF8.self)) else {
            throw AcornError(code: "bad_release", message: String(localized: "The answer about new versions makes no sense."), hint: String(localized: "Try again later."))
        }
        return text
    }

    /// Downloads one file of the release and compares its checksum. A release
    /// older than `oldest` is refused, also when it is signed.
    public func download(_ name: String, into folder: URL, oldest: String) async throws -> URL {
        let (version, sums) = try await signed()
        guard !Self.isNewer(oldest, than: version) else {
            throw AcornError(code: "old_release", message: String(localized: "The version that is offered (\(version)) is older than this one."), hint: String(localized: "Try again later."))
        }
        guard let want = Self.checksum(of: name, in: sums) else {
            throw AcornError(code: "bad_release", message: String(localized: "This release has no \(name)."))
        }
        let (tmp, response) = try await URLSession.shared.download(for: request(name))
        defer { try? FileManager.default.removeItem(at: tmp) }
        try Self.check(response)
        guard try Self.sha256(of: tmp) == want else {
            throw AcornError(code: "bad_release", message: String(localized: "The download of \(name) is damaged."), hint: String(localized: "Try again."))
        }
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let to = folder.appendingPathComponent(name)
        try? FileManager.default.removeItem(at: to)
        try FileManager.default.moveItem(at: tmp, to: to)
        return to
    }

    private func request(_ name: String) -> URLRequest {
        URLRequest(url: folder.appendingPathComponent(name), cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 30)
    }

    private func data(_ name: String, limit: Int) async throws -> Data {
        let (data, response) = try await URLSession.shared.data(for: request(name))
        try Self.check(response)
        guard data.count <= limit else { throw AcornError(code: "bad_release", message: String(localized: "The answer about new versions makes no sense.")) }
        return data
    }

    private static func check(_ response: URLResponse) throws {
        guard let http = response as? HTTPURLResponse, http.statusCode != 200 else { return }
        throw AcornError(code: "no_release", message: String(localized: "New versions of Acorn cannot be found right now."), hint: String(localized: "The answer was \(String(http.statusCode)). Try again later."), status: http.statusCode)
    }

    static func checksum(of name: String, in sums: String) -> String? {
        for line in sums.split(whereSeparator: \.isNewline) {
            let f = line.split(separator: " ", omittingEmptySubsequences: true)
            if f.count == 2, f[1] == name || f[1] == "*" + name, f[0].count == 64 { return f[0].lowercased() }
        }
        return nil
    }

    static func sha256(of file: URL) throws -> String {
        let h = try FileHandle(forReadingFrom: file)
        defer { try? h.close() }
        var hash = SHA256()
        while let part = try h.read(upToCount: 1 << 20), !part.isEmpty { hash.update(data: part) }
        return hash.finalize().map { String(format: "%02x", $0) }.joined()
    }

    /// "0.3.0" is newer than "0.2.9". What is no version is never newer.
    public static func isNewer(_ a: String, than b: String) -> Bool {
        guard let a = parts(a), let b = parts(b) else { return false }
        return b.lexicographicallyPrecedes(a)
    }

    private static func parts(_ v: String) -> [Int]? {
        let core = v.split(separator: "-", maxSplits: 1).first.map(String.init) ?? v
        let n = core.split(separator: ".", omittingEmptySubsequences: false).map { Int($0) }
        guard n.count == 3, !n.contains(nil) else { return nil }
        return n.compactMap { $0 }
    }
}
