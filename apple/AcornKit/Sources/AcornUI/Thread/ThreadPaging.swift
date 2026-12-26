#if os(macOS)
import AppKit

/// Page Up, Page Down, Home and End in the message field move the thread:
/// the field keeps the keyboard all the time, so nothing else could.
enum ThreadPage {
    case up, down, start, end

    init?(_ selector: Selector) {
        switch selector {
        case #selector(NSResponder.scrollPageUp(_:)): self = .up
        case #selector(NSResponder.scrollPageDown(_:)): self = .down
        case #selector(NSResponder.scrollToBeginningOfDocument(_:)): self = .start
        case #selector(NSResponder.scrollToEndOfDocument(_:)): self = .end
        default: return nil
        }
    }
}

extension ScrollHandle {
    /// One screen less a few lines, or all the way.
    func page(_ page: ThreadPage) {
        guard let offset else { return }
        let step = max(40, height - 40), range = range
        let goal = switch page {
        case .up: offset - step
        case .down: offset + step
        case .start: range.lowerBound
        case .end: range.upperBound
        }
        move(by: min(max(goal, range.lowerBound), range.upperBound) - offset)
    }
}
#endif
