import SwiftUI

/// Chips under a message: emoji and count; the user's own are marked. A
/// tap adds or takes away the user's reaction.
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

/// The full emoji picker: the quick row and more by group.
struct EmojiPicker: View {
    var selected: (String) -> Bool
    var onPick: (String) -> Void
    /// A cell grows with the text size, so its column does too.
    private static var cell: CGFloat { textScaled(34) }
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
        // Eight columns, seven gaps of 4, the padding.
        .frame(width: 8 * Self.cell + 7 * 4 + 24, height: 320)
        #if os(iOS)
        .frame(maxWidth: .infinity)
        .acornPartSheet([.medium])
        #endif
    }

    private func section(_ title: String?, _ list: [String]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if let title { Text(title).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
            LazyVGrid(columns: Array(repeating: GridItem(.fixed(Self.cell), spacing: 4), count: 8), alignment: .leading, spacing: 4) {
                ForEach(list, id: \.self) { e in
                    Button {
                        onPick(e)
                        dismiss()
                    } label: {
                        Text(e).font(.system(size: 20))
                            .frame(width: Self.cell, height: Self.cell)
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
