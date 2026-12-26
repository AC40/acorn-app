import Foundation

/// The settings of a run, by their names in main.swift: from the environment,
/// or in a simulator from `bench-settings.txt` in the app's documents
/// (NAME=value lines).
nonisolated enum BenchSettings {
    static func value(_ name: String) -> String? { ProcessInfo.processInfo.environment[name] ?? file[name] }

    private static let file: [String: String] = {
        #if os(iOS)
        let url = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0].appendingPathComponent("bench-settings.txt")
        let lines = (try? String(contentsOf: url, encoding: .utf8))?.split(separator: "\n") ?? []
        return Dictionary(lines.compactMap { l in l.firstIndex(of: "=").map { (String(l[..<$0]), String(l[l.index(after: $0)...])) } }, uniquingKeysWith: { $1 })
        #else
        return [:]
        #endif
    }()
}
