import SwiftUI

struct ReactionChips: View {
    var item: Item
    var alignment: HorizontalAlignment
    var onToggle: (String) -> Void

    var body: some View {
        let groups = item.reactionGroups
        FlowLayout(spacing: 4, alignment: alignment) {
            ForEach(groups) { g in
                Button { onToggle(g.emoji) } label: {
                    HStack(spacing: 3) {
                        Text(g.emoji).font(.system(size: 13))
                        if g.count > 1 {
                            Text("\(g.count)").font(.acornMicro.monospacedDigit())
                                .foregroundStyle(g.mine ? AcornColor.accent : AcornColor.inkSecondary)
                        }
                    }
                    .padding(.horizontal, 7).frame(height: textScaled(22))
                    .acornPill(g.mine ? AcornColor.accentSoft : AcornColor.surface, stroke: g.mine ? AcornColor.accent.opacity(0.45) : AcornColor.hairline)
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .help(help(g))
                .accessibilityLabel(g.mine ? "\(g.emoji) \(g.count), yours" : "\(g.emoji) \(g.count)")
                .accessibilityHint(g.mine ? "Removes your reaction" : "Adds your reaction")
                .transition(.pop)
            }
        }
    }

    func help(_ g: ReactionGroup) -> String {
        var who: [String] = []
        if g.mine { who.append(String(localized: "You")) }
        who += g.botNames
        let names = who.isEmpty ? "" : who.joined(separator: ", ") + " · "
        return names + (g.mine ? String(localized: "Click to remove") : String(localized: "Click to add yours"))
    }
}

#if os(macOS)
struct ReactionPalette: View {
    var isMine: (String) -> Bool
    var toggle: (String) -> Void
    var showMore: () -> Void

    var body: some View {
        ControlGroup {
            ForEach(QuickReactions.emoji, id: \.self) { e in
                Toggle(isOn: Binding(get: { isMine(e) }, set: { _ in toggle(e) })) {
                    Label { Text(e) } icon: { Image(nsImage: Self.colorPicture(of: e)) }
                }
            }
            Button("More Reactions…", systemImage: "face.smiling") { Task { showMore() } }
        }
        .controlGroupStyle(.palette)
    }

    static func colorPicture(of emoji: String) -> NSImage {
        let text = NSAttributedString(string: emoji, attributes: [.font: NSFont.systemFont(ofSize: 18)])
        let picture = NSImage(size: text.size(), flipped: false) { text.draw(in: $0); return true }
        picture.isTemplate = false
        return picture
    }
}
#endif

struct EmojiPicker: View {
    var selected: (String) -> Bool
    var onPick: (String) -> Void
    private static var cell: CGFloat { textScaled(34) }
    @State private var numbers = NumberKeyHints()
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                section(nil, QuickReactions.emoji)
                ForEach(QuickReactions.more, id: \.name) { group in
                    section(group.name, group.emoji)
                }
            }
            .padding(12)
        }
        .frame(width: 8 * Self.cell + 7 * 4 + 24, height: 320)
        .numberedMenu(numbers, rows: NumberedChoices(QuickReactions.emoji, pick: choose))
        #if os(iOS)
        .frame(maxWidth: .infinity)
        .acornPartSheet([.medium])
        #endif
    }

    private func choose(_ emoji: String) {
        onPick(emoji)
        dismiss()
    }

    private func section(_ title: String?, _ list: [String]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if let title { Text(title).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
            LazyVGrid(columns: Array(repeating: GridItem(.fixed(Self.cell), spacing: 4), count: 8), alignment: .leading, spacing: 4) {
                ForEach(list, id: \.self) { e in
                    Button { choose(e) } label: {
                        Text(e).font(.system(size: 20))
                            .makesRoom(forKey: title == nil ? numbers.row(list.firstIndex(of: e)) : nil, in: Self.cell)
                            .background(selected(e) ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(e)
                }
            }
        }
    }
}
