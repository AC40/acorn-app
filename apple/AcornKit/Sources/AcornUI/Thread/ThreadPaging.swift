#if os(macOS)
import AppKit

/// Page Up, Page Down, Home and End in the message field move the thread:
/// the field keeps the keyboard all the time, so nothing else could.
@MainActor
enum ThreadPaging {
    /// True when the key was for the thread. A message longer than its field
    /// scrolls itself, as in any text.
    static func handle(_ selector: Selector, in field: NSTextView) -> Bool {
        let keys = [#selector(NSResponder.scrollPageUp(_:)), #selector(NSResponder.scrollPageDown(_:)),
                    #selector(NSResponder.scrollToBeginningOfDocument(_:)), #selector(NSResponder.scrollToEndOfDocument(_:))]
        guard keys.contains(selector) else { return false }
        if let own = field.enclosingScrollView, field.frame.height > own.contentSize.height + 1 { return false }
        guard let thread = thread(above: field), let content = thread.documentView else { return false }
        let clip = thread.contentView
        let page = max(40, clip.bounds.height - thread.contentInsets.top - thread.contentInsets.bottom - 40)
        let top = -thread.contentInsets.top
        let end = max(top, content.frame.height - clip.bounds.height + thread.contentInsets.bottom)
        let up: CGFloat = content.isFlipped ? -1 : 1
        let y: CGFloat = switch selector {
        case keys[0]: clip.bounds.minY + up * page
        case keys[1]: clip.bounds.minY - up * page
        case keys[2]: content.isFlipped ? top : end
        default: content.isFlipped ? end : top
        }
        clip.scroll(to: NSPoint(x: clip.bounds.minX, y: min(max(y, top), end)))
        thread.reflectScrolledClipView(clip)
        return true
    }

    /// The tallest list over the field, in its column of the window.
    private static func thread(above field: NSView) -> NSScrollView? {
        guard let root = field.window?.contentView else { return nil }
        let place = field.convert(field.bounds, to: nil)
        var found: [NSScrollView] = []
        collect(root, into: &found)
        return found.filter {
            let r = $0.convert($0.bounds, to: nil)
            return $0 !== field.enclosingScrollView && r.minX <= place.midX && r.maxX >= place.midX && r.maxY > place.maxY
        }
        .max { $0.frame.height < $1.frame.height }
    }

    private static func collect(_ view: NSView, into found: inout [NSScrollView]) {
        if let s = view as? NSScrollView { found.append(s) }
        for sub in view.subviews where !sub.isHidden { collect(sub, into: &found) }
    }
}
#endif
