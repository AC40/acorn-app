#if os(macOS)
import Foundation

/// Keeps the reading place of a thread through a new text size. The whole
/// window is drawn anew then, and all text heights change: the row that was at
/// the top of the view is noted before and put there again after.
@MainActor
enum ReadingPlace {
    struct Place: Equatable {
        var chat: String
        /// The row, and how much of it was above the top of the view, 0…1.
        var row: String
        var into: CGFloat
    }

    private struct Open { var chat: String; weak var room: RowRoom? }
    private static var open: [Open] = []
    private static var kept: [Place] = []
    /// Taken by a thread that is not back at its place yet.
    private static var underWay: [Place] = []
    private static var last = Date.distantPast

    /// A thread is on screen. (One chat may be in two windows.)
    static func watch(_ room: RowRoom, chat: String) {
        open.removeAll { $0.room == nil || $0.room === room }
        open.append(Open(chat: chat, room: room))
    }

    static func leave(_ room: RowRoom) { open.removeAll { $0.room == nil || $0.room === room } }

    /// Notes the places of all threads that are scrolled up.
    static func keep() {
        // ⌘+ twice in a row: the threads are not back at their places yet,
        // and what is on screen now is not where the reader was.
        let waiting = underWay + kept
        underWay = []
        defer { last = .now }
        if !waiting.isEmpty, Date.now.timeIntervalSince(last) < 2 { kept = waiting; return }
        kept = open.compactMap { o in o.room?.spot.map { Place(chat: o.chat, row: $0.row, into: $0.into) } }
    }

    /// The place of a thread that was scrolled up, once.
    static func take(chat: String) -> Place? {
        guard let index = kept.firstIndex(where: { $0.chat == chat }) else { return nil }
        let place = kept.remove(at: index)
        underWay.append(place)
        return place
    }

    static func arrived(_ place: Place) { underWay.removeAll { $0 == place } }
}
#endif
