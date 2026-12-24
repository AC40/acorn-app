import SwiftUI

extension Memory {
    /// Whose words it holds: "added by you", "saved by Pip", "says Anna Berg".
    func savedBy(_ bot: String) -> String {
        switch source {
        case .user: return "added by you"
        case .outside: return "says \(saidBy ?? "a text from outside"), not checked"
        case .bot, .auto: return "saved by \(bot)"
        }
    }
}

/// Memories that should always be in front of the bot but have no room there:
/// how many, why, and what helps. Nothing shows while all of them fit.
struct MemoryReachCard: View {
    var botName: String
    var reach: MemoryReach
    /// The bot's memories, for what takes the most room.
    var memories: [Memory]
    var onPin: (Memory) -> Void
    var onEdit: (Memory) -> Void
    var onSearchOnly: (Memory) -> Void
    var onForget: (Memory) -> Void
    var onAsk: () -> Void
    @State private var showsAll = false
    @State private var showsLargest = false

    private static let first = 3

    /// The largest of those that are always there: shortening one makes room.
    private var largest: [Memory] {
        let always = Set(reach.always)
        return Array(memories.filter { always.contains($0.id) }.sorted { $0.content.utf8.count > $1.content.utf8.count }.prefix(3))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: "eye.slash.fill").font(.system(size: 14, weight: .semibold)).foregroundStyle(AcornColor.amber)
                    .frame(width: textScaled(22)).padding(.top, 1).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 5) {
                    Text(reach.leftOut.count == 1 ? "1 key memory is not always there" : "\(reach.leftOut.count) key memories are not always there")
                        .font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                        .accessibilityAddTraits(.isHeader)
                    Text("\(botName) reads its key and pinned memories before every answer, but only up to \(Self.count(reach.budget)) characters. Pinned ones go first, then the newest. The ones below no longer fit: \(botName) finds them only when it searches.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    meter.padding(.top, 3)
                }
            }
            .padding(12)
            let shown = showsAll ? reach.leftOut : Array(reach.leftOut.prefix(Self.first))
            ForEach(shown) { m in
                RowDivider(inset: 44)
                row(m.memory, size: m.size, isOut: true)
            }
            if reach.leftOut.count > shown.count {
                RowDivider(inset: 44)
                foldButton("Show \(reach.leftOut.count - shown.count) More") { Motion.toggle(opening: true) { showsAll = true } }
            }
            if !largest.isEmpty {
                RowDivider(inset: 44)
                foldButton("What Takes the Most Room", open: showsLargest) { Motion.toggle(opening: !showsLargest) { showsLargest.toggle() } }
                if showsLargest {
                    VStack(spacing: 0) {
                        ForEach(largest) { m in
                            RowDivider(inset: 44)
                            row(m, size: m.content.utf8.count, isOut: false)
                        }
                    }
                    .transition(.reveal)
                }
            }
            RowDivider(inset: 44)
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text("Or let \(botName) merge and shorten its memories.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 8)
                Button("Ask \(botName)…", action: onAsk).buttonStyle(.acornSecondary(small: true)).lineLimit(1)
                    .accessibilityHint("Opens the chat with the message written; you send it")
            }
            .padding(.leading, 44).padding(.trailing, 12).padding(.vertical, 9)
        }
        .acornSurface(stroke: AcornColor.amber.opacity(0.45))
        .accessibilityIdentifier("memory.reach")
    }

    private var meter: some View {
        let need = reach.used + reach.leftOut.reduce(0) { $0 + $1.size }
        return VStack(alignment: .leading, spacing: 4) {
            GeometryReader { g in
                ZStack(alignment: .leading) {
                    Capsule().fill(AcornColor.amber.opacity(0.35))
                    Capsule().fill(AcornColor.moss).frame(width: g.size.width * CGFloat(reach.used) / CGFloat(max(need, 1)))
                }
            }
            .frame(height: 5)
            Text("\(Self.count(reach.used)) always there, \(Self.count(need - reach.used)) without room").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        }
        .accessibilityElement(children: .combine)
    }

    private func row(_ m: Memory, size: Int, isOut: Bool) -> some View {
        HStack(alignment: .top, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(PlainText.fromMarkdown(m.content)).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(2)
                Text(facts(m, size)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            Spacer(minLength: 8)
            Button("Shorten…") { onEdit(m) }.buttonStyle(.acornSecondary(small: true)).fixedSize()
            Menu {
                if isOut, !m.pinned { Button("Pin, So It Goes First", systemImage: "pin") { onPin(m) } }
                if !isOut, m.pinned { Button("Unpin", systemImage: "pin.slash") { onPin(m) } }
                Button("Find Only by Search", systemImage: "magnifyingglass") { onSearchOnly(m) }
                Divider()
                Button("Forget", systemImage: "trash", role: .destructive) { onForget(m) }
            } label: { Image(systemName: "ellipsis") }
                .menuStyle(.button).buttonStyle(.acornIcon(size: 26)).menuIndicator(.hidden).fixedSize()
                .accessibilityLabel("More for this memory")
        }
        .padding(.leading, 44).padding(.trailing, 12).padding(.vertical, 9)
    }

    private func facts(_ m: Memory, _ size: Int) -> String {
        let parts: [String?] = [m.pinned ? "pinned" : nil, "\(Self.count(size)) characters", m.savedBy(botName), m.botId == nil ? "shared by all bots" : nil]
        return parts.compactMap(\.self).joined(separator: " · ")
    }

    private func foldButton(_ title: String, open: Bool? = nil, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Text(title)
                if let open { Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).rotationEffect(.degrees(open ? 180 : 0)).accessibilityHidden(true) }
                Spacer(minLength: 0)
            }
            .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
            .padding(.leading, 44).padding(.trailing, 12).padding(.vertical, 9)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .accessibilityValue(open.map { $0 ? "Open" : "Closed" } ?? "")
    }

    private static func count(_ n: Int) -> String { n.formatted(.number) }

    /// What the bot is asked to do; the user sees it and sends it.
    static func request(_ n: Int) -> String {
        "Your key memories no longer all fit in front of you (\(n) left out). Please look through your key and pinned memories, merge the ones that belong together and shorten long ones, without losing a fact. Then tell me in a few lines what you changed."
    }
}
