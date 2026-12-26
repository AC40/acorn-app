import SwiftUI

/// What a bot has learned in the last week, for the user to look over: who
/// said it and what it was before. Nothing shows when nothing is new.
struct LearnedCard: View {
    var botName: String
    var learned: [Learned]
    var onEdit: (Memory) -> Void
    var onForget: (Memory) -> Void
    @State private var showsAll = false

    private static let first = 3

    var body: some View {
        SettingsGroup(String(localized: "Learned this week"), footer: String(localized: "Put right what is wrong: your word replaces what others said.")) {
            let shown = showsAll ? learned : Array(learned.prefix(Self.first))
            ForEach(Array(shown.enumerated()), id: \.element.id) { i, l in
                if i > 0 { RowDivider(inset: 12) }
                row(l)
            }
            if learned.count > Self.first {
                RowDivider(inset: 12)
                FoldRow(title: showsAll ? String(localized: "Show Less") : String(localized: "Show All \(learned.count)"), inset: PageMetrics.rowInset) {
                    Motion.toggle(opening: !showsAll) { showsAll.toggle() }
                }
            }
        }
    }

    static func words(_ before: Learned.Before) -> String {
        switch before {
        case .memory(let text): String(localized: "Before: \(text)")
        case .past(let line): line.prefix(1).uppercased() + line.dropFirst()
        }
    }

    private func row(_ l: Learned) -> some View {
        HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 3) {
                Text(MarkdownCache.shared.attributed(l.memory.content)).font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                if let before = l.before.first {
                    Text(Self.words(before)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
                Text("\(l.changed ? String(localized: "Changed") : String(localized: "New")) · \(l.memory.savedBy(botName)) · \(l.memory.updatedAt.shortRelative)").font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            Menu {
                Button("Correct…", systemImage: "pencil") { onEdit(l.memory) }
                Divider()
                Button("Forget", systemImage: "trash", role: .destructive) { onForget(l.memory) }
            } label: { Image(systemName: "ellipsis") }
                .menuStyle(.button).buttonStyle(.acornIcon(size: 26)).menuIndicator(.hidden).fixedSize().fingerMenu()
                .accessibilityLabel("More for \(l.memory.content)")
        }
        .groupRow(vertical: 9)
    }
}

/// "Forget this": the exact words, in all that the bot reads. It cannot be
/// undone, so it says first what will happen, and then what still has it.
struct ForgetSheet: View {
    var botId: String
    var botName: String
    var onDone: () -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var working = false
    /// The words are in very many places; the user has to say it once more.
    @State private var isCommon = false
    @State private var error: AcornError?
    @State private var result: Forgotten?

    private var words: [String] { ForgetInput.words(text) }

    var body: some View {
        SheetScaffold(String(localized: "Forget Something"), size: CGSize(width: 520, height: 420), cancelTitle: result == nil ? String(localized: "Cancel") : nil, confirm: confirm) {
            Form {
                if let result {
                    Section { ForEach(Self.lines(result, bot: botName), id: \.self) { Text($0).font(.acornBody).foregroundStyle(AcornColor.ink) } }
                } else {
                    Section {
                        FormTextArea(String(localized: "Exact words"), text: $text, prompt: String(localized: "One a line: a code, a name, a number"), lines: 2...6)
                    } footer: {
                        Text("\(botName) loses these words in its memory, open work, summaries and notes, and no longer sees them in your chat and mail. Your own messages stay as they are. This cannot be undone.")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    }
                    if let error { ErrorMessageView(error) }
                }
            }
            .formStyle(.grouped)
            .onChange(of: text) { isCommon = false; error = nil }
        }
    }

    private var confirm: SheetConfirm {
        if result != nil { return SheetConfirm(String(localized: "Done")) { dismiss() } }
        return SheetConfirm(isCommon ? String(localized: "Forget All of Them") : String(localized: "Forget"), disabled: working || words.isEmpty, action: forget)
    }

    private func forget() {
        working = true
        Task {
            do {
                result = try await store.api.forget(bot: botId, ForgetInput(words: words, sure: isCommon))
                error = nil
                Haptics.success()
                onDone()
            } catch {
                let e = AcornError.from(error)
                isCommon = e.code == "too_common"
                self.error = e
            }
            working = false
        }
    }

    static func lines(_ r: Forgotten, bot: String) -> [String] {
        var out = [String(localized: "\(bot) no longer knows it.")]
        if !r.memories.isEmpty { out.append(r.memories.count == 1 ? String(localized: "1 memory was changed.") : String(localized: "\(r.memories.count) memories were changed.")) }
        if r.messages > 0 { out.append(r.messages == 1 ? String(localized: "1 message in your chat has it. Only you still see it there.") : String(localized: "\(r.messages) messages in your chat have it. Only you still see it there.")) }
        if !r.filesLeft.isEmpty { out.append(String(localized: "Still in these files: \(r.filesLeft.joined(separator: ", "))")) }
        if !r.otherBots.isEmpty { out.append(String(localized: "Other bots remember it too: \(r.otherBots.map { "@" + $0 }.joined(separator: ", "))")) }
        out.append(String(localized: "Backups of the server keep it until they are replaced."))
        return out
    }
}
