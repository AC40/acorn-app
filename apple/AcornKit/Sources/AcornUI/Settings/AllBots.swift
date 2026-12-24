import AcornKit
import SwiftUI

// "All bots" beside a list of bots: everywhere the same switch, mark and words.

extension AcornStore {
    func share(of ids: some Collection<String>) -> Share {
        let n = bots.count { ids.contains($0.id) }
        return n == 0 ? .none : n == bots.count ? .all : .some
    }

    /// "All bots" says it better than every face in a row.
    func isEverybodys(_ item: AccessItem) -> Bool { isForAll(item) || bots.count > 1 && share(of: item) == .all }

    /// The line under "All bots".
    func allBotsNote(_ item: AccessItem) -> String? {
        switch share(of: item) {
        case .some: "\(bots(with: item).count) of \(bots.count) have it"
        case .all where isForAll(item): "Also the bots you make later"
        case .all where item.canBeForAll: "New bots start without it"
        case .all, .none: nil
        }
    }
}

/// On for all, for some, or for none, as a round mark.
struct ShareMark: View {
    var share: AcornStore.Share
    var tint = AcornColor.moss
    var size: CGFloat = 16
    /// The pointer is on it: a click does something.
    var hovered = false

    var body: some View {
        Image(systemName: share == .all ? "checkmark.circle.fill" : share == .some ? "minus.circle" : "circle")
            .font(.system(size: size, weight: share == .none ? .regular : .semibold))
            .foregroundStyle(share == .none ? AcornColor.inkTertiary.opacity(hovered ? 1 : 0.55) : tint)
            .contentTransition(.symbolEffect(.replace))
    }
}

/// The first row of a form that lists bots with switches: all on, or all off.
struct AllBotsToggle: View {
    var chosen: [String]
    var note: String?
    var set: (Bool) -> Void
    @Environment(AcornStore.self) private var store

    init(chosen: [String], note: String? = nil, set: @escaping (Bool) -> Void) {
        self.chosen = chosen
        self.note = note
        self.set = set
    }

    var body: some View {
        let share = store.share(of: chosen)
        Toggle(isOn: Binding(get: { share == .all }, set: { set($0) })) {
            AllBotsLabel(note: note ?? (share == .some ? "\(store.bots.count { chosen.contains($0.id) }) of \(store.bots.count) chosen" : nil))
        }
        .tint(AcornColor.moss)
        .accessibilityIdentifier("bots.all")
    }
}

struct AllBotsLabel: View {
    var note: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text("All bots")
            if let note { Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
        }
    }
}
