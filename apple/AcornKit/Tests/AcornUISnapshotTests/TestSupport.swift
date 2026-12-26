import Foundation
import Testing

/// Waits until something holds. A fault fails the test by name instead of
/// hanging the whole run. The limit is long because every test here runs on
/// the main actor, and each step of one waits its turn.
func until(_ what: String, sourceLocation: SourceLocation = #_sourceLocation, _ holds: @MainActor () async -> Bool) async throws {
    let end = ContinuousClock.now + .seconds(60)
    while !(await holds()) {
        guard ContinuousClock.now < end else {
            Issue.record("timed out: \(what)", sourceLocation: sourceLocation)
            return
        }
        try await Task.sleep(for: .milliseconds(10))
    }
}

/// The best of several runs: other programs on the Mac only make one slower.
func fastest(_ work: () -> Void) -> Duration {
    (0..<10).map { _ in ContinuousClock().measure(work) }.min()!
}

/// The Swift files of the repository, for tests that read the source.
enum SourceFiles {
    /// The folder `apple`.
    static var apple: URL { (0..<4).reduce(URL(fileURLWithPath: #filePath)) { url, _ in url.deletingLastPathComponent() } }

    /// Every Swift file below a folder of `apple/`, by its path in that folder,
    /// with its texts as they stand in English (`withPlainTexts`).
    static func swift(in folder: String = "AcornKit/Sources/AcornUI") throws -> [(name: String, text: String)] {
        let root = apple.appendingPathComponent(folder)
        let all = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil)?.compactMap { $0 as? URL } ?? []
        let files = all.filter { $0.pathExtension == "swift" }
        try #require(!files.isEmpty, "No Swift files in \(root.path)")
        return try files.map { (String($0.path.dropFirst(root.path.count + 1)), try String(contentsOf: $0, encoding: .utf8).withPlainTexts) }
    }
}

extension Trait where Self == ConditionTrait {
    /// The sources are on the Mac that builds, not on a device.
    nonisolated static var readsTheSource: Self {
        #if os(macOS)
        .enabled(if: true)
        #else
        .disabled("The sources are not on this device")
        #endif
    }

    /// Pictures are for a person to look at, and take minutes to draw.
    nonisolated static var pictures: Self { .enabled(if: Snapshot.folder != nil, "Set ACORN_SNAPSHOT_DIR to draw the pictures") }
}
