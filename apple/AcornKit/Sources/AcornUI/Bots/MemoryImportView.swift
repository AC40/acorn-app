import AcornKit
import SwiftUI
import UniformTypeIdentifiers

/// Brings over what another assistant knows about the user: ask it, paste the
/// answer, check the list. Only what is ticked at the end is saved.
struct MemoryImportSheet: View {
    var botId: String
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var pasted = ""
    /// A file stays out of the field: a long one would make it slow.
    @State private var file: ReadFile?
    @State private var forAll = false
    @State private var found: MemoryImportList?
    @State private var drafts: [Draft] = []
    @State private var work: Work?
    @State private var running: Task<Void, Never>?
    @State private var choosing = false
    @State private var targeted = false
    @State private var copied = false
    @State private var error: AcornError?

    struct ReadFile { var name: String; var text: String }
    enum Work { case reading, sorting, saving }
    struct Draft: Identifiable, Equatable {
        var id: Int
        var item: MemoryImportItem
        var on: Bool
        /// Without words there is nothing to save.
        var isSaved: Bool { on && !item.text.trimmed.isEmpty }
    }

    init(botId: String, found: MemoryImportList? = nil) {
        self.botId = botId
        _found = State(initialValue: found)
        _drafts = State(initialValue: Self.drafts(found))
    }

    static func drafts(_ list: MemoryImportList?) -> [Draft] {
        (list?.items ?? []).enumerated().map { Draft(id: $0.offset, item: $0.element, on: $0.element.isWanted) }
    }

    private var botName: String { store.bot(botId)?.name ?? String(localized: "The bot") }
    private var text: String { file?.text ?? pasted }
    private var saved: [Draft] { drafts.filter(\.isSaved) }

    private var confirm: SheetConfirm {
        if found == nil { return SheetConfirm(work == .reading ? String(localized: "Reading…") : String(localized: "Continue"), disabled: work != nil || text.trimmed.isEmpty) { read() } }
        let n = saved.count
        return SheetConfirm(work == .saving ? String(localized: "Saving…") : n == 1 ? String(localized: "Save 1 Memory") : String(localized: "Save \(n) Memories"), disabled: work != nil || n == 0, action: save)
    }

    var body: some View {
        SheetScaffold(String(localized: "Import Memories"), size: CGSize(width: 600, height: 660), cancelTitle: found == nil ? String(localized: "Cancel") : String(localized: "Back"), onCancel: back, confirm: confirm) {
            Group { if let found { check(found) } else { source } }
                .background(AcornColor.page)
        }
        .fileImporter(isPresented: $choosing, allowedContentTypes: [.plainText, .json, UTType(filenameExtension: "md") ?? .plainText]) { if case .success(let url) = $0 { take(url) } }
        .interactiveDismissDisabled(found != nil)
        .onDisappear { running?.cancel() }
        .accessibilityIdentifier("memory.import")
    }

    // MARK: Asking and pasting

    private var source: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                Text("ChatGPT, Claude or another assistant may know you well already. Take that with you: you check every line before \(botName) remembers it.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                if let error { ErrorMessageView(error) }
                SettingsGroup(String(localized: "1. Ask the other assistant")) {
                    FoldingText(MemoryImportText.question, lines: 4).font(.acornCallout).foregroundStyle(AcornColor.ink)
                        .frame(maxWidth: .infinity, alignment: .leading).groupRow(vertical: 12)
                    RowDivider(inset: 0)
                    SettingsRow(title: String(localized: "Send it this message"), subtitle: String(localized: "Use a chat where its memory is on.")) {
                        Button(copied ? "Copied" : "Copy", systemImage: copied ? "checkmark" : "doc.on.doc") {
                            Clipboard.copy(MemoryImportText.question)
                            Haptics.success()
                            copied = true
                        }
                        .buttonStyle(.acornSecondary(small: true))
                        .accessibilityLabel(copied ? "Copied" : "Copy the message")
                        .accessibilityIdentifier("memory.import.copy")
                    }
                }
                SettingsGroup(String(localized: "2. Bring its answer here")) {
                    if let file {
                        SettingsRow(icon: "doc.text", iconTint: AcornColor.sky, title: file.name, subtitle: String(localized: "\(file.text.count.formatted()) characters")) {
                            Button("Remove") { self.file = nil }.buttonStyle(.acornSecondary(small: true))
                        }
                    } else {
                        TextEditor(text: $pasted)
                            .font(.acornBody).scrollContentBackground(.hidden).frame(height: 150).padding(8)
                            .overlay(alignment: .topLeading) {
                                if pasted.isEmpty {
                                    Text("Paste the answer").font(.acornBody).foregroundStyle(AcornColor.inkTertiary)
                                        .padding(.horizontal, 13).padding(.vertical, 8).allowsHitTesting(false).accessibilityHidden(true)
                                }
                            }
                            .accessibilityLabel("The answer of the other assistant")
                            .accessibilityIdentifier("memory.import.text")
                        RowDivider(inset: 0)
                        SettingsRow(title: String(localized: "Or a file"), subtitle: String(localized: "Text, Markdown, or the memories of an export as JSON")) {
                            Button("Choose File…") { choosing = true }.buttonStyle(.acornSecondary(small: true))
                        }
                    }
                }
                VStack(alignment: .leading, spacing: 8) {
                    Text("Who may know it").acornSectionLabel()
                    SegmentedChoice(String(localized: "Who may know it"), selection: $forAll, options: [false, true]) { $0 ? String(localized: "All bots") : String(localized: "Only \(botName)") }.frame(maxWidth: 340)
                }
            }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .dropDestination(for: URL.self) { urls, _ in
            guard let url = urls.first(where: \.isFileURL) else { return false }
            take(url)
            return true
        } isTargeted: { targeted = $0 }
        .overlay { if targeted { ImportDropHint(symbol: "doc.text", text: String(localized: "Drop a text file")) } }
        .animation(Motion.quick, value: targeted)
        .disabled(work != nil)
    }

    // MARK: Checking

    private func check(_ list: MemoryImportList) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 14) {
                if let error { ErrorMessageView(error) }
                if list.prose { proseNote }
                if work == .sorting {
                    SkeletonRows(count: 6, avatar: false)
                } else if drafts.isEmpty {
                    EmptyStateView(symbol: "text.magnifyingglass", title: String(localized: "Nothing found"), message: String(localized: "There is nothing in this text to remember. Go back and paste the whole answer."))
                } else {
                    HStack {
                        Text(Self.summary(drafts, leftOut: list.leftOut)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 8)
                        let all = drafts.allSatisfy(\.on)
                        Button(all ? "Untick All" : "Tick All") { for i in drafts.indices { drafts[i].on = !all } }.buttonStyle(.acornSecondary(small: true))
                    }
                    // Lazy: there can be 500.
                    ForEach($drafts) { $d in MemoryImportRow(draft: $d) }
                }
            }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private var proseNote: some View {
        SettingsGroup {
            SettingsRow(icon: "text.alignleft", iconTint: AcornColor.sky, title: String(localized: "This is running text"),
                        subtitle: String(localized: "Below are just its sentences. The brain of \(botName) can make a better list. The text is sent to it for that, like a message.")) {
                Button(work == .sorting ? "Stop" : "Sort It") { if work == .sorting { stop() } else { read(sorted: true) } }
                    .buttonStyle(.acornSecondary(small: true)).disabled(work == .saving)
                    .accessibilityIdentifier("memory.import.sort")
            }
        }
    }

    static func summary(_ drafts: [Draft], leftOut: Int) -> String {
        var s = drafts.count == 1 ? String(localized: "1 thing found.") : String(localized: "\(drafts.count) things found.")
        let off = drafts.count { !$0.item.isWanted }
        if off > 0 { s += " " + (off == 1 ? String(localized: "One is unticked, see why below it.") : String(localized: "\(off) are unticked, see why below them.")) }
        if leftOut > 0 { s += " " + String(localized: "\(leftOut) more did not fit: import them in a second round.") }
        return s + " " + String(localized: "A star means the bot always has it in mind.")
    }

    // MARK: Doing it

    private func back() {
        guard found != nil else { return dismiss() }
        stop()
        error = nil
        withAnimation(Motion.standard) { found = nil }
    }

    private func stop() {
        running?.cancel()
        running = nil
        work = nil
    }

    private func take(_ url: URL) {
        error = nil
        Task {
            do {
                let text = try await Task.detached { try MemoryImportText.read(url) }.value
                file = ReadFile(name: url.lastPathComponent, text: text)
            } catch { self.error = AcornError.from(error) }
        }
    }

    private func read(sorted: Bool = false) {
        work = sorted ? .sorting : .reading
        error = nil
        running = Task { [text = self.text] in
            do {
                let list = try await store.acrossRestart {
                    try await store.api.readMemoryImport(text, bot: forAll ? nil : botId, sortBy: sorted ? botId : nil)
                }
                guard !Task.isCancelled else { return }
                drafts = Self.drafts(list)
                withAnimation(Motion.standard) { found = list }
            } catch {
                // Stopped by the user, who may have started something else.
                guard !Task.isCancelled else { return }
                self.error = AcornError.from(error)
            }
            work = nil
        }
    }

    private func save() {
        work = .saving
        error = nil
        running = Task {
            do {
                try await store.saveMemoryImport(saved.map { d in
                    var item = d.item
                    item.text = item.text.trimmed
                    return item
                }, bot: forAll ? nil : botId)
                Haptics.success()
                dismiss()
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            work = nil
        }
    }
}

/// One line of the list: tick, words to change, and the star.
private struct MemoryImportRow: View {
    @Binding var draft: MemoryImportSheet.Draft

    var body: some View {
        let core = draft.item.kind == .core
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Button { draft.on.toggle() } label: {
                Image(systemName: draft.on ? "checkmark.circle.fill" : "circle").font(.system(size: 16, weight: draft.on ? .semibold : .regular))
                    .foregroundStyle(draft.on ? AcornColor.moss : AcornColor.inkTertiary)
                    .frame(minWidth: 24, minHeight: 24).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Remember: \(draft.item.text)").accessibilityValue(draft.on ? "On" : "Off")
            VStack(alignment: .leading, spacing: 4) {
                TextField(String(localized: "Memory (one)", defaultValue: "Memory"), text: $draft.item.text, axis: .vertical).textFieldStyle(.plain)
                    .font(.acornBody).foregroundStyle(draft.on ? AcornColor.ink : AcornColor.inkTertiary)
                if draft.item.secret == true {
                    CautionNote(text: String(localized: "It looks like a password or a key. Keep those in Settings › Secrets, not in a memory."))
                } else if let known = draft.item.known {
                    CautionNote(text: String(localized: "Already known: \(known)"), symbol: "equal.circle.fill", tint: AcornColor.inkTertiary)
                }
            }
            Button { draft.item.kind = core ? .fact : .core } label: {
                Image(systemName: core ? "star.fill" : "star").font(.system(size: 12)).foregroundStyle(core ? AcornColor.amber : AcornColor.inkTertiary)
                    .frame(minWidth: 24, minHeight: 24).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(core ? "Always in mind" : "Found by search")
            .accessibilityLabel("Always in mind").accessibilityValue(core ? "On" : "Off")
        }
        .groupRow(vertical: 9)
        .acornGroup()
    }
}
