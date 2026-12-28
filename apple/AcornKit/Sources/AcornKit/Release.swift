import CryptoKit
import Foundation

public struct AcornRelease: Sendable {
    public static let standard = URL(string: "https://github.com/AC40/acorn-app/releases/latest/download")!
    public static let source = URL(string: "https://github.com/AC40/acorn-app")!
    public static let guides = URL(string: "https://github.com/AC40/acorn-app/blob/main/docs/")!

    public static let keys = ["O8KqWtTdfbPvlsO2VOd2oFW9FP56+AJmfh3C1iwGeHg="]

    public static let nightly = URL(string: "https://github.com/AC40/acorn-app/releases/download/nightly")!

    public var folder: URL
    public var keys: [String]
    public var nightlies = false
    public init(folder: URL = Self.standard, keys: [String] = Self.keys) {
        self.folder = folder
        self.keys = keys
    }

    public static func notes(of version: String) -> URL { source.appendingPathComponent("releases/tag/v\(version)") }

    public static let current: AcornRelease = {
        func named(_ key: String) -> String? { (Bundle.main.object(forInfoDictionaryKey: key) as? String).flatMap { $0.isEmpty ? nil : $0 } }
        guard let folder = named("AcornReleaseURL").flatMap(URL.init(string:)) else { return AcornRelease() }
        return AcornRelease(folder: folder, keys: named("AcornReleaseKey").map { [$0] } ?? keys)
    }()

    public func latest() async throws -> String { try await signed().version }

    private typealias Signed = (version: String, sums: String, folder: URL)

    private func signed() async throws -> Signed {
        let release = try await signed(in: folder)
        guard nightlies, folder == Self.standard else { return release }
        do {
            let night = try await signed(in: Self.nightly)
            return Self.takes(night.version, over: release.version) ? (night.version, night.sums, Self.files(ofNightly: night.version)) : release
        } catch let error as AcornError where error.status == 404 { return release }
    }

    static func takes(_ nightly: String, over release: String) -> Bool { night(nightly) != nil && isNewer(nightly, than: release) }
    static func files(ofNightly version: String) -> URL { nightly.deletingLastPathComponent().appendingPathComponent("v\(version)") }

    private func signed(in folder: URL) async throws -> Signed {
        let version = try await data("VERSION", in: folder, limit: 100), sums = try await data("SHA256SUMS", in: folder, limit: 100_000), signature: Data
        do { signature = try await data("SHA256SUMS.sig", in: folder, limit: 100) } catch let error as AcornError where error.status == 404 {
            throw AcornError(code: "unsigned_release", message: String(localized: "The new version is not signed, so Acorn does not install it."), hint: String(localized: "Try again later."))
        }
        return (try Self.check(version: version, sums: sums, signature: signature, keys: keys), String(decoding: sums, as: UTF8.self), folder)
    }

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

    public func download(_ name: String, into folder: URL, oldest: String) async throws -> URL {
        let (version, sums, source) = try await signed()
        guard !Self.isNewer(oldest, than: version) else {
            throw AcornError(code: "old_release", message: String(localized: "The version that is offered (\(version)) is older than this one."), hint: String(localized: "Try again later."))
        }
        guard let want = Self.checksum(of: name, in: sums) else {
            throw AcornError(code: "bad_release", message: String(localized: "This release has no \(name)."))
        }
        let (tmp, response) = try await URLSession.shared.download(for: request(name, in: source))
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

    private func request(_ name: String, in folder: URL) -> URLRequest {
        URLRequest(url: folder.appendingPathComponent(name), cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 30)
    }

    private func data(_ name: String, in folder: URL, limit: Int) async throws -> Data {
        let (data, response) = try await URLSession.shared.data(for: request(name, in: folder))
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

    public static func isNewer(_ a: String, than b: String) -> Bool {
        guard let x = parts(a), let y = parts(b) else { return false }
        guard x == y, let before = night(b) else { return y.lexicographicallyPrecedes(x) }
        return night(a).map { $0 > before } ?? !a.contains("-")
    }

    public static func isNightly(_ v: String) -> Bool { night(v) != nil }

    private static func night(_ v: String) -> Int? {
        guard parts(v) != nil, let mark = v.range(of: "-nightly.") else { return nil }
        let n = v[mark.upperBound...]
        return !n.isEmpty && n.allSatisfy { $0.isASCII && $0.isNumber } ? Int(n) : nil
    }

    private static func parts(_ v: String) -> [Int]? {
        let core = v.split(separator: "-", maxSplits: 1).first.map(String.init) ?? v
        let n = core.split(separator: ".", omittingEmptySubsequences: false).map { Int($0) }
        guard n.count == 3, !n.contains(nil) else { return nil }
        return n.compactMap { $0 }
    }
}
