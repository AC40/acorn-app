import Foundation

/// The lines picked in a file, for a quote. Lines count from 1.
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

    /// A press on one line: it starts a new selection there.
    public mutating func start(_ line: Int) {
        anchor = line
        head = line
    }

    /// A drag, or a press with Shift: the selection reaches to this line.
    public mutating func extend(to line: Int) {
        if anchor == nil { anchor = line }
        head = line
    }

    /// A tap where there is no Shift key (iPhone): the first picks a line,
    /// the next reaches to another line, a tap on the only picked line lets
    /// go of it, and with several lines picked a tap starts again.
    public mutating func tap(_ line: Int) {
        guard let range else { return start(line) }
        if range.count > 1 { start(line) } else if range.lowerBound == line { clear() } else { extend(to: line) }
    }

    public mutating func clear() {
        anchor = nil
        head = nil
    }

    /// The text of the picked lines.
    public func text(in lines: [String]) -> String {
        guard let r = range?.clamped(to: 1...max(lines.count, 1)), !lines.isEmpty else { return "" }
        return lines[(r.lowerBound - 1)...(r.upperBound - 1)].joined(separator: "\n")
    }
}
