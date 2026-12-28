#if os(macOS)
import Foundation

@MainActor
enum ReadingPlace {
    struct Place: Equatable {
        var chat: String
        var row: String
        var into: CGFloat
    }

    private struct Open { var chat: String; weak var room: RowRoom? }
    private static var open: [Open] = []
    private static var kept: [Place] = []
    private static var underWay: [Place] = []
    private static var last = Date.distantPast

    static func watch(_ room: RowRoom, chat: String) {
        open.removeAll { $0.room == nil || $0.room === room }
        open.append(Open(chat: chat, room: room))
    }

    static func leave(_ room: RowRoom) { open.removeAll { $0.room == nil || $0.room === room } }

    static func keep() {
        let waiting = underWay + kept
        underWay = []
        defer { last = .now }
        if !waiting.isEmpty, Date.now.timeIntervalSince(last) < 2 { kept = waiting; return }
        kept = open.compactMap { o in o.room?.spot.map { Place(chat: o.chat, row: $0.row, into: $0.into) } }
    }

    static func take(chat: String) -> Place? {
        guard let index = kept.firstIndex(where: { $0.chat == chat }) else { return nil }
        let place = kept.remove(at: index)
        underWay.append(place)
        return place
    }

    static func arrived(_ place: Place) { underWay.removeAll { $0 == place } }
}
#endif
