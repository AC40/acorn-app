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
    @State private var step: Step
    @State private var running: Running?
    @State private var choosing = false
    @State private var targeted = false
    @State private var error: AcornError?

    struct ReadFile { var name: String; var text: String }
    enum Work { case reading, sorting, saving }
    private struct Running { var work: Work; var task: Task<Void, Never> }

    /// What a list was made from: the same answer for the same bots gives the same list.
    struct Source: Equatable { var text: String; var forAll: Bool }

    /// A list that was read, with what the user changed in it.
    struct Checklist {
        var source: Source
        var list: MemoryImportList
        var drafts: [Draft]

        init(_ list: MemoryImportList, from source: Source) {
            self.source = source
            self.list = list
            drafts = MemoryImportSheet.drafts(list)
        }
    }

    /// Asking and pasting, then checking.
    enum Step {
        /// `left`: the list the user came back from.
        case paste(left: Checklist?)
        case check(Checklist)

        /// The list on screen.
        var checklist: Checklist? { if case .check(let c) = self { c } else { nil } }

        /// Also those of a list the user came back from: its rows are still
        /// asked while they fade out.
        var drafts: [Draft] {
            get {
                switch self {
                case .check(let c), .paste(let c?): c.drafts
                case .paste: []
                }
            }
            set {
                switch self {
                case .check(var c): c.drafts = newValue; self = .check(c)
                case .paste(var c?): c.drafts = newValue; self = .paste(left: c)
                case .paste: break
                }
            }
        }

        mutating func goBack() { if case .check(let c) = self { self = .paste(left: c) } }

        /// Back to the list of this answer, as the user left it. False: it must be read.
        mutating func returns(to source: Source) -> Bool {
            guard case .paste(let left?) = self, left.source == source else { return false }
            self = .check(left)
            return true
        }
    }

    struct Draft: Identifiable, Equatable {
        var id: Int
        var item: MemoryImportItem
        var on: Bool
        /// Without words there is nothing to save.
        var isSaved: Bool { on && !item.text.trimmed.isEmpty }
    }

    init(botId: String, found: MemoryImportList? = nil) {
        self.botId = botId
        _step = State(initialValue: found.map { .check(Checklist($0, from: Source(text: "", forAll: false))) } ?? .paste(left: nil))
    }

    static func drafts(_ list: MemoryImportList) -> [Draft] {
        list.items.enumerated().map { Draft(id: $0.offset, item: $0.element, on: $0.element.isWanted) }
    }

    private var botName: String { store.bot(botId)?.name ?? String(localized: "The bot") }
    private var text: String { file?.text ?? pasted }
    private var work: Work? { running?.work }
    private var checks: Bool { step.checklist != nil }
    private var saved: [Draft] { step.drafts.filter(\.isSaved) }

    private var confirm: SheetConfirm {
        if !checks { return SheetConfirm(work == .reading ? String(localized: "Reading…") : String(localized: "Continue"), disabled: work != nil || text.trimmed.isEmpty) { read() } }
        let n = saved.count
        return SheetConfirm(work == .saving ? String(localized: "Saving…") : n == 1 ? String(localized: "Save 1 Memory") : String(localized: "Save \(n) Memories"), disabled: work != nil || n == 0, action: save)
    }

    var body: some View {
        SheetScaffold(String(localized: "Import Memories"), size: CGSize(width: 600, height: 660), cancelTitle: checks ? String(localized: "Back") : String(localized: "Cancel"), onCancel: back,
                      cancelDisabled: work == .saving, confirm: confirm) {
            Group { if let c = step.checklist { check(c) } else { source } }
                .background(AcornColor.page)
        }
        .fileImporter(isPresented: $choosing, allowedContentTypes: [.plainText, .json, UTType(filenameExtension: "md") ?? .plainText]) { if case .success(let url) = $0 { take(url) } }
        .interactiveDismissDisabled(checks)
        .onDisappear { running?.task.cancel() }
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
                        CopyButton(text: MemoryImportText.question, title: String(localized: "Copy")).buttonStyle(.acornSecondary(small: true))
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

    private func check(_ checklist: Checklist) -> some View {
        let list = checklist.list, drafts = checklist.drafts
        return ScrollView {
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
                        Button(all ? "Untick All" : "Tick All") { step.drafts = drafts.map { var d = $0; d.on = !all; return d } }.buttonStyle(.acornSecondary(small: true))
                    }
                    // Lazy: there can be 500.
                    ForEach($step.drafts) { $d in MemoryImportRow(draft: $d) }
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
        guard checks else { return dismiss() }
        stop()
        error = nil
        withAnimation(Motion.standard) { step.goBack() }
    }

    private func stop() {
        running?.task.cancel()
        running = nil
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
        let source = Source(text: text, forAll: forAll)
        error = nil
        if !sorted, withAnimation(Motion.standard, { step.returns(to: source) }) { return }
        running = Running(work: sorted ? .sorting : .reading, task: Task {
            do {
                let list = try await store.acrossRestart {
                    try await store.api.readMemoryImport(source.text, bot: source.forAll ? nil : botId, sortBy: sorted ? botId : nil)
                }
                guard !Task.isCancelled else { return }
                withAnimation(Motion.standard) { step = .check(Checklist(list, from: source)) }
            } catch {
                // Stopped by the user, who may have started something else.
                guard !Task.isCancelled else { return }
                self.error = AcornError.from(error)
            }
            running = nil
        })
    }

    private func save() {
        guard let source = step.checklist?.source else { return }
        error = nil
        running = Running(work: .saving, task: Task {
            do {
                try await store.saveMemoryImport(saved.map { d in
                    var item = d.item
                    item.text = item.text.trimmed
                    return item
                }, bot: source.forAll ? nil : botId)
                Haptics.success()
                dismiss()
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            running = nil
        })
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
