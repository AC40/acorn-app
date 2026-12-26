import SwiftUI

/// The instructions of a bot, with who changed them and when. They are saved
/// by themselves: on leaving the field, and after a longer pause in writing,
/// because every save is a version in the history.
struct BotInstructionsSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @State private var text = ""
    /// The instructions the text started from.
    @State private var base = ""
    @State private var saver = Autosaver()
    @State private var historyTick = 0
    @FocusState private var isWriting: Bool

    /// Someone else (another bot, another device) saved while this was edited.
    private var changedElsewhere: Bool { bot.instructions != base && hasEdits && !saver.isSaving }
    private var hasEdits: Bool { text.trimmed != base.trimmed && text.trimmed != bot.instructions.trimmed }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("How this bot should think, talk and work. Every brain gets these instructions.")
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            TextEditor(text: $text)
                .font(.acornBody)
                .scrollContentBackground(.hidden)
                .padding(10)
                #if os(macOS)
                .frame(height: 340)
                #else
                .frame(minHeight: 320)
                #endif
                .acornSurface()
                .focused($isWriting)
                .accessibilityLabel("Instructions")
            if changedElsewhere { conflict }
            if let error = saver.error { ErrorMessageView(error) { save() } }
            HStack {
                Text("\(text.count) characters")
                Spacer()
                if let status { Text(status) }
            }
            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            InstructionHistoryGroup(bot: bot, tick: historyTick) { restored in
                base = restored.instructions
                text = restored.instructions
            }
            .padding(.top, 10)
        }
        .onAppear { text = bot.instructions; base = bot.instructions }
        .autosaves(text, after: .seconds(15)) { closing in
            // With another version in between, the user chooses. Text is never
            // lost: on closing it is saved, the other one is in the history.
            if closing || !changedElsewhere { save(closing: closing) }
        }
        .onChange(of: isWriting) { _, writing in if !writing, !changedElsewhere { save() } }
        .onChange(of: bot.instructions) { _, now in
            // Text that nobody is editing follows; edits stay.
            // The answer to a save of this page comes back in `save`.
            if !hasEdits || text.trimmed == base.trimmed {
                text.follow(now, from: base)
                base = now
            }
            historyTick += 1
        }
    }

    private var conflict: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(AcornColor.amber).accessibilityHidden(true)
            Text("The instructions were changed while you were writing. Your text replaces that version when you close this page; it stays in the history.")
                .foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            Button("Discard My Text") { text = bot.instructions; base = bot.instructions }
                .buttonStyle(.acornSecondary(small: true))
            Button("Keep Mine") { save() }
                .buttonStyle(.acornSecondary(small: true))
        }
        .font(.acornCallout)
        .padding(10)
        .acornSurface(AcornColor.amber.opacity(0.1), radius: Radius.m, stroke: AcornColor.amber.opacity(0.4))
    }

    private var status: String? {
        if saver.isSaving { return String(localized: "Saving…") }
        if hasEdits { return changedElsewhere || saver.error != nil ? String(localized: "Not saved") : nil }
        return saver.hasSaved ? String(localized: "Saved") : nil
    }

    private func save(closing: Bool = false) {
        // A deleted bot has nothing to save.
        guard hasEdits, store.bot(bot.id) != nil else { return }
        let sent = text
        saver.save(onError: closing ? { store.report($0) } : nil) {
            let now = try await store.updateBot(bot.id, BotPatch(instructions: sent))
            text.follow(now.instructions, from: sent)
            base = now.instructions
            historyTick += 1
        }
    }
}

/// The versions of the instructions, newest first.
struct InstructionHistoryGroup: View {
    var bot: Bot
    /// Changes when there may be a new version.
    var tick: Int
    var onRestore: (Bot) -> Void
    @Environment(AcornStore.self) private var store
    @State private var entries: [Entry]?
    @State private var error: AcornError?
    @State private var showsAll = false
    @State private var open: InstructionVersion?

    private static let first = 5

    /// A version with what it did to the one before. Worked out once per
    /// load: the page is drawn again with every letter that is written on it.
    nonisolated struct Entry: Identifiable, Sendable {
        var version: InstructionVersion
        var change: String
        var id: InstructionVersion.ID { version.id }

        /// `versions`: newest first. Away from the main thread: a hundred long
        /// texts take long enough to be felt while writing.
        @concurrent static func list(_ versions: [InstructionVersion]) async -> [Entry] {
            versions.enumerated().map { i, v in
                let before = versions.dropFirst(i + 1).first
                let change = v.restoredFrom.map { String(localized: "Brought back version \($0)") }
                    ?? before.map { TextChanges(from: $0.text, to: v.text).summary } ?? String(localized: "First version")
                return Entry(version: v, change: change)
            }
        }
    }

    var body: some View {
        SettingsGroup(String(localized: "History"), footer: String(localized: "Every saved version, also those that other bots wrote. Open one to compare it or to bring it back.")) {
            if let entries {
                let shown = showsAll ? entries : Array(entries.prefix(Self.first))
                if entries.isEmpty {
                    Text("No versions yet. The first one is kept when you save.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(12)
                }
                ForEach(Array(shown.enumerated()), id: \.element.id) { i, e in
                    if i > 0 { RowDivider(inset: 50) }
                    row(e, isNow: i == 0)
                }
                if entries.count > shown.count {
                    RowDivider(inset: 50)
                    FoldRow(title: String(localized: "Show All \(entries.count) Versions"), inset: 12) { Motion.toggle(opening: true) { showsAll = true } }
                }
            } else if let error {
                ErrorMessageView(error) { Task { await load() } }.padding(12)
            } else {
                SkeletonRows(count: 2, avatar: true)
            }
        }
        .task(id: "\(bot.id) \(tick)") { await load() }
        .sheet(item: $open) { v in
            InstructionVersionSheet(bot: bot, versions: entries?.map(\.version) ?? [v], version: v) { restored in
                onRestore(restored)
                Task { await load() }
            }
        }
    }

    private func row(_ e: Entry, isNow: Bool) -> some View {
        let v = e.version
        return Button { open = v } label: {
            HStack(spacing: 10) {
                InstructionAuthorIcon(author: v.author).frame(width: textScaled(28), height: textScaled(28))
                VStack(alignment: .leading, spacing: 1) {
                    HStack(spacing: 6) {
                        Text(v.author.title(store: store)).font(.acornBody).foregroundStyle(AcornColor.ink).lineLimit(1)
                        if isNow { Tag(String(localized: "Now"), tint: AcornColor.moss) }
                    }
                    Text(e.change).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 8)
                Text(v.createdAt.formatted(date: .abbreviated, time: .shortened)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .multilineTextAlignment(.trailing)
                RowChevron()
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, 12).padding(.vertical, 8)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("Compares this version")
        .accessibilityIdentifier("instructions.version.\(v.version)")
    }

    private func load() async {
        do {
            entries = await Entry.list(try await store.api.instructionHistory(bot: bot.id))
            error = nil
        } catch {
            // A list that is on screen stays.
            if entries == nil { self.error = AcornError.from(error) }
        }
    }
}

extension InstructionVersion.Writer {
    func title(store: AcornStore) -> String {
        switch kind {
        case .user: String(localized: "You")
        case .bot: store.bot(id)?.name ?? name ?? String(localized: "A bot")
        case .unknown: String(localized: "Before the history began")
        }
    }
}

struct InstructionAuthorIcon: View {
    var author: InstructionVersion.Writer
    @Environment(AcornStore.self) private var store

    var body: some View {
        if author.kind == .bot, let bot = store.bot(author.id) {
            BlobView(avatar: bot.avatar, animated: false)
        } else {
            Image(systemName: author.kind == .user ? "person.fill" : author.kind == .bot ? "questionmark" : "clock")
                .font(.system(size: 12, weight: .medium)).foregroundStyle(AcornColor.inkSecondary)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(AcornColor.control, in: Circle())
        }
    }
}

/// One version: what it changed, how it differs from now, or its whole text;
/// and the way to bring it back.
struct InstructionVersionSheet: View {
    enum Mode: Hashable, CaseIterable {
        case change, now, text
        var title: String {
            switch self {
            case .change: String(localized: "Changes")
            case .now: String(localized: "Against now")
            case .text: String(localized: "Whole text")
            }
        }
    }
    var bot: Bot
    var versions: [InstructionVersion]
    var version: InstructionVersion
    var onRestore: (Bot) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var mode = Mode.change
    @State private var restoring = false
    @State private var error: AcornError?

    private var isNow: Bool { version.text == bot.instructions }
    private var before: InstructionVersion? { versions.first { $0.version < version.version } }
    private var modes: [Mode] { Mode.allCases.filter { ($0 != .now || !isNow) && ($0 != .change || before != nil) } }

    var body: some View {
        SheetScaffold(String(localized: "Version \(version.version)"), size: CGSize(width: 620, height: 560), cancelTitle: String(localized: "Close"),
                      confirm: isNow ? nil : SheetConfirm(restoring ? String(localized: "Restoring…") : String(localized: "Restore This Version"), disabled: restoring, action: restore)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    HStack(spacing: 10) {
                        InstructionAuthorIcon(author: version.author).frame(width: textScaled(32), height: textScaled(32))
                        VStack(alignment: .leading, spacing: 1) {
                            Text(version.author.title(store: store)).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                            Text(version.createdAt.formatted(date: .abbreviated, time: .shortened)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                        Spacer()
                        if isNow { Tag(String(localized: "Now"), tint: AcornColor.moss) }
                    }
                    .accessibilityElement(children: .combine)
                    if let error { ErrorMessageView(error) }
                    if modes.count > 1 {
                        SegmentedChoice(String(localized: "Show"), selection: $mode, options: modes) { $0.title }
                    }
                    content
                    if !isNow {
                        Text("Restoring adds a new version with this text. Nothing in the history is lost, and \(bot.name) uses it from its next turn.")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .onAppear { if !modes.contains(mode) { mode = modes[0] } }
    }

    @ViewBuilder private var content: some View {
        switch mode {
        case .change: if let before { TextChangesView(changes: TextChanges(from: before.text, to: version.text)) }
        // From what is there now to what a restore gives.
        case .now: TextChangesView(changes: TextChanges(from: bot.instructions, to: version.text))
        case .text:
            Text(version.text.isEmpty ? String(localized: "No instructions.") : version.text).font(.acornBody)
                .foregroundStyle(version.text.isEmpty ? AcornColor.inkSecondary : AcornColor.ink)
                .textSelection(.enabled)
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .acornSurface()
        }
    }

    private func restore() {
        restoring = true
        Task {
            defer { restoring = false }
            do {
                let now = try await store.restoreInstructions(bot: bot.id, version: version.version)
                Haptics.success()
                onRestore(now)
                dismiss()
            } catch { self.error = AcornError.from(error) }
        }
    }
}

/// The lines two texts do not share: red with − went, green with + came.
struct TextChangesView: View {
    var changes: TextChanges

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(changes.summary).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
            if !changes.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(changes.rows.enumerated()), id: \.offset) { _, row in line(row) }
                }
                .padding(.vertical, 6)
                .background(AcornColor.surface)
                .acornClipped()
            }
        }
    }

    @ViewBuilder private func line(_ row: TextChanges.Row) -> some View {
        switch row {
        case .same(let text): textLine(" ", [.init(text: text, changed: false)], AcornColor.ink, nil, "")
        case .removed(let pieces): textLine("−", pieces, AcornColor.rust, AcornColor.rust, String(localized: "Removed:") + " ")
        case .added(let pieces): textLine("+", pieces, AcornColor.moss, AcornColor.moss, String(localized: "Added:") + " ")
        case .skipped(let n):
            Text("\(n) lines are the same").font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
                .padding(.vertical, 4).padding(.leading, 32)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(AcornColor.sunken.opacity(0.6))
        }
    }

    private func textLine(_ sign: String, _ pieces: [TextChanges.Piece], _ tint: Color, _ ground: Color?, _ spoken: String) -> some View {
        var text = AttributedString()
        for p in pieces {
            var a = AttributedString(p.text)
            // A mark on the words, only when a part of the line stayed.
            if let ground, p.changed, pieces.count > 1 { a.backgroundColor = ground.opacity(0.24) }
            text += a
        }
        return HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(sign).font(.system(size: 12, weight: .bold, design: .monospaced)).foregroundStyle(tint).frame(width: textScaled(12))
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.ink)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, 12).padding(.vertical, 3)
        .background(ground?.opacity(0.09) ?? .clear)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spoken + pieces.map(\.text).joined())
    }
}
