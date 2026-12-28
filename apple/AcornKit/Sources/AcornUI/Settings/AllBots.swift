import AcornKit
import SwiftUI

extension AcornStore {
    func share(of ids: some Collection<String>) -> Share {
        let n = bots.count { ids.contains($0.id) }
        return n == 0 ? .none : n == bots.count ? .all : .some
    }

    func isEverybodys(_ item: AccessItem) -> Bool { isForAll(item) || bots.count > 1 && share(of: item) == .all }

    func chosenNote(_ ids: some Collection<String>) -> String? {
        share(of: ids) == .some ? String(localized: "\(bots.count { ids.contains($0.id) }) of \(bots.count) selected") : nil
    }

    func allBotsNote(_ item: AccessItem) -> String? {
        switch share(of: item) {
        case .some: String(localized: "\(bots(with: item).count) of \(bots.count) enabled")
        case .all where isForAll(item): String(localized: "Includes future bots")
        case .all where item.canBeForAll: String(localized: "New bots won’t get access automatically")
        case .all, .none: nil
        }
    }
}

struct ShareMark: View {
    var share: AcornStore.Share
    var tint = AcornColor.moss
    var size: CGFloat = 16
    var hovered = false

    var body: some View {
        Image(systemName: share == .all ? "checkmark.circle.fill" : share == .some ? "minus.circle" : "circle")
            .font(.system(size: size, weight: share == .none ? .regular : .semibold))
            .foregroundStyle(share == .none ? AcornColor.inkTertiary.opacity(hovered ? 1 : 0.55) : tint)
            .contentTransition(.symbolEffect(.replace))
    }
}

struct AllBotsToggle: View {
    var chosen: [String]
    var note: String?
    var set: (Bool) -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        let share = store.share(of: chosen)
        Toggle(isOn: Binding(get: { share == .all }, set: { set($0) })) {
            AllBotsLabel(note: note ?? store.chosenNote(chosen))
        }
        .tint(AcornColor.moss)
        .accessibilityIdentifier("bots.all")
    }
}

struct BotSwitches<Control: View>: View {
    var title: String
    var note: String?
    var showsAll: Bool
    var botNote: (Bot) -> String? = { _ in nil }
    @ViewBuilder var control: (Bot?) -> Control
    @Environment(AcornStore.self) private var store

    var body: some View {
        SettingsGroup(title) {
            if showsAll {
                row(nil) {
                    SymbolTile("person.2", tint: AcornColor.accent)
                    AllBotsLabel(note: note).font(.acornBody).foregroundStyle(AcornColor.ink)
                }
            }
            ForEach(Array(store.bots.enumerated()), id: \.element.id) { i, bot in
                if i > 0 || showsAll { RowDivider(inset: 52) }
                row(bot) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 28, height: 28)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(bot.name).font(.acornBody).foregroundStyle(AcornColor.ink)
                        if let note = botNote(bot) { Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                    }
                }
            }
            if store.bots.isEmpty, store.hasLoaded { Text("No bots yet.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(12) }
        }
    }

    private func row(_ bot: Bot?, @ViewBuilder label: () -> some View) -> some View {
        HStack(spacing: Space.m) {
            label()
            Spacer(minLength: Space.s)
            control(bot)
        }
        .groupRow(vertical: 7)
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
