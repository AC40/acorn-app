import Foundation
import Testing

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

func fastest(_ work: () -> Void) -> Duration {
    (0..<10).map { _ in ContinuousClock().measure(work) }.min()!
}

enum SourceFiles {
    static var apple: URL { (0..<4).reduce(URL(fileURLWithPath: #filePath)) { url, _ in url.deletingLastPathComponent() } }

    static func swift(in folder: String = "AcornKit/Sources/AcornUI") throws -> [(name: String, text: String)] {
        let root = apple.appendingPathComponent(folder)
        let all = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil)?.compactMap { $0 as? URL } ?? []
        let files = all.filter { $0.pathExtension == "swift" }
        try #require(!files.isEmpty, "No Swift files in \(root.path)")
        return try files.map { (String($0.path.dropFirst(root.path.count + 1)), try String(contentsOf: $0, encoding: .utf8).withPlainTexts) }
    }
}

extension Trait where Self == ConditionTrait {
    nonisolated static var readsTheSource: Self {
        #if os(macOS)
        .enabled(if: true)
        #else
        .disabled("The sources are not on this device")
        #endif
    }

    nonisolated static var pictures: Self { .enabled(if: Snapshot.folder != nil, "Set ACORN_SNAPSHOT_DIR to draw the pictures") }
}
