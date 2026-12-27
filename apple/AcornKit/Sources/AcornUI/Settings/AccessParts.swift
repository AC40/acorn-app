import SwiftUI

// The parts that show who may use what, on every page the same: a row with
// its bots, the switches, and the sheet of one thing with all bots.

/// The picture of a thing a bot can use.
struct AccessIcon: View {
    var item: AccessItem
    var size: CGFloat = 28
    @Environment(AcornStore.self) private var store

    var body: some View {
        switch item {
        case .ability(let a): SymbolTile(a.symbol, tint: AcornColor.accent, size: size)
        case .mail: SymbolTile("envelope", tint: AcornColor.sky, size: size)
        case .calendars: SymbolTile("calendar", tint: AcornColor.moss, size: size)
        case .apple(let k): SymbolTile(AppleKindInfo.of(k).symbol, tint: AppleKindInfo.of(k).tint, size: size)
        case .connection(let id):
            if let c = store.connections.first(where: { $0.id == id }) { ConnectionIcon(c, size: size) }
        case .secret: SymbolTile("key.fill", tint: AcornColor.amber, size: size)
        }
    }
}

/// The dot and the words of a state.
struct AccessStateLine: View {
    var state: AccessState
    var showsDot = true

    var body: some View {
        HStack(spacing: 5) {
            if showsDot { Circle().fill(state.color).frame(width: 6, height: 6).accessibilityHidden(true) }
            Text(state.text).lineLimit(PlatformTouch.isTouch ? 4 : 2).multilineTextAlignment(.leading)
        }
        .font(.acornCaption)
        .foregroundStyle(state.level == .broken ? AcornColor.rust : AcornColor.inkSecondary)
    }
}

/// The bots that may use something, as faces. "All bots" and "No bots" in words.
struct BotFaces: View {
    var bots: [Bot]
    var isAll = false
    var size: CGFloat = 22
    #if os(iOS)
    private let most = 2
    #else
    private let most = 4
    #endif

    var body: some View {
        Group {
            if isAll {
                Text("All bots").foregroundStyle(AcornColor.inkSecondary)
            } else if bots.isEmpty {
                Text("No bots").foregroundStyle(AcornColor.inkTertiary)
            } else {
                HStack(spacing: 4) {
                    ForEach(bots.prefix(most)) { BlobView(avatar: $0.avatar, animated: false).frame(width: size, height: size) }
                    if bots.count > most { Text("+\(bots.count - most)").foregroundStyle(AcornColor.inkSecondary) }
                }
            }
        }
        .font(.acornCaption)
        .fixedSize()
    }

    static func words(_ bots: [Bot], isAll: Bool) -> String {
        isAll ? String(localized: "All bots have access") : bots.isEmpty ? String(localized: "No bots have access") : String(localized: "For \(bots.map(\.name).allOf)")
    }
}

/// A row of a thing that bots use: picture, name, state, the bots, an arrow.
struct AccessRow: View {
    var item: AccessItem
    /// Words in place of the state.
    var note: String?
    @Environment(AcornStore.self) private var store
    @Environment(\.dynamicTypeSize) private var textSize

    var body: some View {
        let state = store.state(of: item), bots = store.bots(with: item), all = store.isEverybodys(item)
        let showsBots = state.level != .off || !bots.isEmpty
        HStack(spacing: Space.m) {
            AccessIcon(item: item, size: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(ServerAddressSettings.breaksAtDots(store.title(of: item))).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(2)
                if let d = store.distinction(of: item) { Text(d).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle) }
                AccessStateLine(state: note.map { .init(level: state.level, text: $0) } ?? state, showsDot: state.level != .off && (!item.isAbility || item == .ability(.computer)))
                // Large text needs the whole width.
                if textSize.isAccessibilitySize, showsBots { BotFaces(bots: bots, isAll: all) }
            }
            Spacer(minLength: Space.s)
            if !textSize.isAccessibilitySize, showsBots { BotFaces(bots: bots, isAll: all) }
            RowChevron()
        }
        .groupRow(vertical: Space.s + 2)
        .contentShape(Rectangle())
        .settingsMark(store.title(of: item))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([store.title(of: item), note ?? state.text, BotFaces.words(bots, isAll: all)].joined(separator: ". "))
        .accessibilityAddTraits(.isButton)
    }
}

extension AcornStore {
    /// Sets it, and shows the wish at once. When the server refuses, the wish
    /// is taken back. One that was changed again meanwhile stays.
    func setAccess(_ item: AccessItem, bot: Bot?, on: Bool, wish: Binding<Bool?>) {
        wish.wrappedValue = on
        Task {
            do { try await setAccess(item, bot: bot, on: on) } catch { report(error); Haptics.error() }
            if wish.wrappedValue == on { wish.wrappedValue = nil }
        }
    }
}

/// The switch of one bot for one thing. It shows the wish at once and takes
/// it back when the server refuses.
struct AccessSwitch: View {
    var item: AccessItem
    /// nil: all bots at once.
    var bot: Bot?
    var label: String
    @Environment(AcornStore.self) private var store
    @State private var wish: Bool?

    private var isOn: Bool { bot.map { store.allows(item, $0) } ?? (store.share(of: item) == .all) }

    var body: some View {
        Toggle(label, isOn: Binding(get: { wish ?? isOn }, set: { store.setAccess(item, bot: bot, on: $0, wish: $wish) }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            .accessibilityLabel(label)
            .accessibilityIdentifier("access.\(item.id).\(bot?.handle ?? "all")")
    }
}

/// All bots with a switch each, for one thing. Saved with each click.
struct AccessPicker: View {
    var item: AccessItem
    var title = String(localized: "Allowed bots")
    @Environment(AcornStore.self) private var store

    var body: some View {
        BotSwitches(title: title, note: store.allBotsNote(item), showsAll: store.bots.count > 1 || item.canBeForAll && !store.bots.isEmpty, botNote: { store.accessNote(item, $0) }) { bot in
            AccessSwitch(item: item, bot: bot, label: bot?.name ?? String(localized: "All bots"))
        }
    }
}

/// The same switches as rows of a form.
struct AccessToggles: View {
    var item: AccessItem
    @Environment(AcornStore.self) private var store

    var body: some View {
        if store.bots.count > 1 || item.canBeForAll {
            LabeledContent { AccessSwitch(item: item, bot: nil, label: String(localized: "All bots")) } label: { AllBotsLabel(note: store.allBotsNote(item)) }
        }
        ForEach(store.bots) { bot in
            LabeledContent { AccessSwitch(item: item, bot: bot, label: bot.name) } label: {
                HStack(spacing: 8) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 20, height: 20)
                    Text(bot.name)
                }
            }
        }
    }
}

/// One thing with its bots: opened from a row of Settings › Access.
struct AccessSheet: View {
    var item: AccessItem
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        SheetScaffold(store.title(of: item), size: CGSize(width: 460, height: min(560, 300 + CGFloat(store.bots.count) * 44)), cancelTitle: nil,
                      confirm: SheetConfirm(String(localized: "Done")) { dismiss() }) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    HStack(spacing: Space.m) {
                        AccessIcon(item: item, size: 34)
                        VStack(alignment: .leading, spacing: 2) {
                            // The title of the sheet has one line, a long name needs more.
                            if store.title(of: item).count > 24 { Text(store.title(of: item)).font(item.isSecret ? .acornMono : .acornBody).foregroundStyle(AcornColor.ink) }
                            AccessStateLine(state: store.state(of: item), showsDot: !item.isAbility)
                        }
                    }
                    AccessPicker(item: item)
                }
                .padding(20)
            }
            .background(AcornColor.page)
        }
    }
}

struct FoldTitle: View {
    var title: String
    var body: some View { Text(title).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent) }
}

/// The last row of a long group: "Show 72 More".
struct FoldRow: View {
    var title: String
    var note: String?
    /// For a row that stays and closes again: an arrow shows which it is.
    var isOpen: Bool?
    /// Counts as in `RowDivider`: from a row with 12 points of room.
    var inset: CGFloat
    var action: () -> Void
    @Environment(\.groupInset) private var groupInset

    var body: some View {
        Button(action: action) {
            HStack(spacing: Space.xs) {
                FoldTitle(title: title)
                if let isOpen {
                    Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.accent)
                        .rotationEffect(.degrees(isOpen ? 180 : 0)).accessibilityHidden(true)
                }
                Spacer(minLength: Space.s)
                if let note { Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
            }
            .padding(.leading, inset < Space.m ? inset : inset + groupInset - Space.m).padding(.trailing, max(groupInset, Space.m)).padding(.vertical, 12)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .accessibilityValue(isOpen.map { $0 ? String(localized: "Open (state)", defaultValue: "Open") : String(localized: "Closed") } ?? "")
    }
}
