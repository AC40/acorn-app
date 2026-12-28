import Foundation

public struct CodeFence: Sendable {
    public let marks: String
    public let info: String

    public init?(_ line: some StringProtocol) {
        let text = line.trimmingCharacters(in: .whitespacesAndNewlines)
        guard text.hasPrefix("```") || text.hasPrefix("~~~") else { return nil }
        marks = String(text.prefix { $0 == text.first })
        info = text.dropFirst(marks.count).trimmingCharacters(in: .whitespaces)
        if marks.first == "`", info.contains("`") { return nil }
    }

    public func closes(_ line: some StringProtocol) -> Bool {
        let text = line.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.hasPrefix(marks) && text.allSatisfy { $0 == marks.first }
    }
}
