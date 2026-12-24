import CryptoKit
import Foundation

/// Where new versions of Acorn come from: a folder with `VERSION`,
/// `SHA256SUMS`, the programs and the apps (tools/release.sh makes it).
public struct AcornRelease: Sendable {
    public static let standard = URL(string: "https://github.com/AC40/acorn-app/releases/latest/download")!
    public static let source = URL(string: "https://github.com/AC40/acorn-app")!
    /// The guides people read before they have an app that can show them.
    public static let guides = URL(string: "https://github.com/AC40/acorn-app/blob/main/docs/")!

    public var folder: URL
    public init(folder: URL = Self.standard) { self.folder = folder }

    /// The folder of this build; `AcornReleaseURL` in the Info.plist changes it.
    public static let current: AcornRelease = {
        let named = Bundle.main.object(forInfoDictionaryKey: "AcornReleaseURL") as? String
        return AcornRelease(folder: named.flatMap { $0.isEmpty ? nil : URL(string: $0) } ?? standard)
    }()

    public func latest() async throws -> String {
        let text = String(decoding: try await data("VERSION", limit: 100), as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        guard Self.parts(text) != nil else { throw AcornError(code: "bad_release", message: "The answer about new versions makes no sense.") }
        return text
    }

    /// Downloads one file of the release and compares its checksum.
    public func download(_ name: String, into folder: URL) async throws -> URL {
        let sums = String(decoding: try await data("SHA256SUMS", limit: 100_000), as: UTF8.self)
        guard let want = Self.checksum(of: name, in: sums) else {
            throw AcornError(code: "bad_release", message: "This release has no \(name).")
        }
        let (tmp, response) = try await URLSession.shared.download(for: request(name))
        defer { try? FileManager.default.removeItem(at: tmp) }
        try Self.check(response)
        guard try Self.sha256(of: tmp) == want else {
            throw AcornError(code: "bad_release", message: "The download of \(name) is damaged.", hint: "Try again.")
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
        guard data.count <= limit else { throw AcornError(code: "bad_release", message: "The answer about new versions makes no sense.") }
        return data
    }

    private static func check(_ response: URLResponse) throws {
        guard let http = response as? HTTPURLResponse, http.statusCode != 200 else { return }
        throw AcornError(code: "no_release", message: "New versions of Acorn cannot be found right now.", hint: "The answer was \(http.statusCode). Try again later.", status: http.statusCode)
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
