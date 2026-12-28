import Foundation

public struct LineSelection: Equatable, Sendable {
    public private(set) var anchor: Int?
    public private(set) var head: Int?

    public init() {}
    public init(_ range: ClosedRange<Int>) {
        anchor = range.lowerBound
        head = range.upperBound
    }

    public var range: ClosedRange<Int>? {
        guard let anchor, let head else { return nil }
        return min(anchor, head)...max(anchor, head)
    }

    public func contains(_ line: Int) -> Bool { range?.contains(line) == true }

    public mutating func start(_ line: Int) {
        anchor = line
        head = line
    }

    public mutating func extend(to line: Int) {
        if anchor == nil { anchor = line }
        head = line
    }

    public mutating func tap(_ line: Int) {
        guard let range else { return start(line) }
        if range.count > 1 { start(line) } else if range.lowerBound == line { clear() } else { extend(to: line) }
    }

    public mutating func clear() {
        anchor = nil
        head = nil
    }

    public func text(in lines: [String]) -> String {
        guard let r = range?.clamped(to: 1...max(lines.count, 1)), !lines.isEmpty else { return "" }
        return lines[(r.lowerBound - 1)...(r.upperBound - 1)].joined(separator: "\n")
    }
}
