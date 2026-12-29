import SwiftUI

public struct MemoryListView: View {
    var botId: String
    var isPart: Bool
    var all: PanelLink?
    var onCount: ((Int) -> Void)?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var folder: MemoryFolder?
    @State private var shownBot: String?
    @State private var query = ""
    @State private var newText = ""
    @State private var error: AcornError?
    @State private var editing: MemoryFile?
    @State private var deleting: MemoryFile?
    @State private var imports = false

    public init(botId: String) {
        self.botId = botId
        isPart = false
    }

    init(partOf botId: String, all: PanelLink?, onCount: @escaping (Int) -> Void) {
        self.botId = botId
        self.all = all
        self.onCount = onCount
        isPart = true
    }

    private struct Version: Equatable {
        var bot: String
        var tick: Int
    }

    private var botName: String { store.bot(botId)?.name ?? String(localized: "the bot") }

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if !isPart { top }
            if let error { ErrorMessageView(error) }
            if let folder {
                if isPart { lines(folder.files) } else { notes(folder.files) }
            } else if error == nil {
                SkeletonRows(count: 3, avatar: false)
            }
            if !isPart, store.maySetUp {
                Button("Import From Another Assistant…") { imports = true }.buttonStyle(.acornSecondary(small: true))
                    .accessibilityIdentifier("memory.importButton")
            }
        }
        #if os(iOS)
        .modifier(PageSearch(isOn: !isPart, text: $query, prompt: String(localized: "Search memory")))
        #endif
        .onAppear { if !isPart, let q = app.memoryQuery { query = q; app.memoryQuery = nil } }
        .loads(id: Version(bot: botId, tick: store.memoryTick(of: botId))) { await load() }
        .sheet(item: $editing) { file in
            TextEditorSheet(title: String(localized: "Edit \(file.titled.title)"), text: file.content,
                            note: String(localized: "You can use Markdown. A first line that starts with # is the title.")) {
                try await store.saveMemoryFile(file, $0, bot: botId)
            }
        }
        .sheet(isPresented: $imports) { MemoryImportSheet(botId: botId) }
    }

    @ViewBuilder private var top: some View {
        Text("What this bot remembers across conversations and brains. It keeps these notes itself. You can read, change and delete them.")
            .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).acornPageNote()
        #if os(macOS)
        SearchField(String(localized: "Search memory"), text: $query)
        #endif
        HStack {
            TextField("Teach \(botName) something…", text: $newText).textFieldStyle(.plain).onSubmit(add)
            Button("Add", action: add).buttonStyle(.acornPrimary(small: true)).disabled(newText.trimmed.isEmpty)
        }
        .groupRow(vertical: 9)
        .acornField()
        if let folder, MemoryRoomCard.isNeeded(folder), MemorySearch(query).isEmpty {
            MemoryRoomCard(botName: botName, folder: folder, onAsk: askToTidyUp)
        }
    }

    @ViewBuilder private func notes(_ files: [MemoryFile]) -> some View {
        let search = MemorySearch(query)
        let groups = MemoryGroup.groups(of: files.filter(search.matches))
        if groups.isEmpty {
            Text(search.isEmpty ? "Nothing remembered yet." : "Nothing matches.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).acornPageNote()
        }
        ForEach(groups) { group in
            SettingsGroup(group.title) {
                ForEach(Array(group.files.enumerated()), id: \.element.id) { i, file in
                    if i > 0 { RowDivider() }
                    asksToDelete(file, MemoryNoteRow(file: file, botName: botName, query: query) { actions(file) })
                }
            }
        }
    }

    @ViewBuilder private func lines(_ files: [MemoryFile]) -> some View {
        if files.isEmpty {
            Text("Nothing remembered yet.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
        } else {
            PanelList(items: MemoryGroup.groups(of: files).flatMap(\.files), all: all, dividerInset: Self.partDivider) { file in
                asksToDelete(file, Button { all?.run() } label: { MemoryNoteLine(file: file) }
                    .buttonStyle(.acornRow)
                    .contextMenu { actions(file) })
            }
        }
    }

    #if os(iOS)
    private static let partDivider: CGFloat? = 34
    #else
    private static let partDivider: CGFloat? = nil
    #endif

    @ViewBuilder private func actions(_ file: MemoryFile) -> some View {
        Button("Edit…", systemImage: "pencil") { editing = file }
        Divider()
        Button("Delete…", systemImage: "trash", role: .destructive) { deleting = file }
    }

    private func asksToDelete(_ file: MemoryFile, _ row: some View) -> some View {
        row.confirmationDialog("Delete “\(file.titled.title)”?", isPresented: $deleting.holds(file), titleVisibility: .visible) {
            Button("Delete", role: .destructive) { delete(file) }
        } message: {
            Text(file.shared ? "All your bots lose what it says. This cannot be undone." : "\(botName) loses what it says. This cannot be undone.")
        }
    }

    private func load() async {
        if shownBot != botId { folder = nil }
        do {
            let now = try await store.api.memory(bot: botId)
            guard !Task.isCancelled else { return }
            if now != folder { folder = now }
            shownBot = botId
            onCount?(now.files.count)
            error = nil
        } catch {
            show(error)
        }
    }

    private func show(_ error: any Error) {
        let e = AcornError.from(error)
        if e.code != "cancelled" { self.error = e }
    }

    private func add() {
        let text = newText.trimmed
        guard !text.isEmpty else { return }
        newText = ""
        Task {
            do {
                try await store.teach(bot: botId, text)
                Haptics.success()
            } catch {
                if newText.isEmpty { newText = text }
                show(error)
            }
        }
    }

    private func delete(_ file: MemoryFile) {
        Task {
            do { try await store.deleteMemoryFile(file, bot: botId) } catch { show(error) }
        }
    }

    private func askToTidyUp() {
        app.open(bot: botId)
        app.composerTypeAhead = MemoryRoomCard.request
        app.composerFocusToken += 1
        app.botSettings = nil
        dismiss()
    }
}

private extension MemoryGroup {
    var title: String? {
        switch place {
        case .top: nil
        case .folder(let name): name
        case .shared: String(localized: "Shared with all bots")
        }
    }
}

struct MemoryNoteRow<Actions: View>: View {
    var file: MemoryFile
    var botName: String
    var query: String
    @ViewBuilder var actions: Actions
    @State private var isOpen = false

    var body: some View {
        let note = file.titled, head = FoldedText.head(note.body, .note), search = MemorySearch(query)
        let isFoundBelow = head.map { !search.matches(note.title + "\n" + $0) } ?? false
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                WrappingName(note.title).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink).accessibilityAddTraits(.isHeader)
                Spacer(minLength: Space.s)
                Menu { actions } label: { Image(systemName: "ellipsis") }
                    .menuStyle(.button).buttonStyle(.acornIcon(size: 26)).menuIndicator(.hidden).fixedSize().fingerMenu()
                    .accessibilityLabel("More for \(note.title)")
            }
            if !note.body.isEmpty {
                MarkdownView(isOpen || isFoundBelow ? note.body : head ?? note.body, size: .callout)
                    .environment(\.selectsTextInPlace, false)
                    .environment(\.searchMarks, search.isEmpty ? nil : SearchQuery(query))
            }
            if head != nil, !isFoundBelow {
                Button(isOpen ? "Show Less" : "Show More") { Motion.toggle(opening: !isOpen) { isOpen.toggle() } }.buttonStyle(.acornLink)
            }
            Text(facts).font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
        }
        .groupRow(vertical: 12)
        .contentShape(Rectangle())
        .contextMenu { actions }
        .accessibilityElement(children: .contain)
    }

    private var facts: String {
        let changed = String(localized: "Changed \(file.updatedAt.ago())")
        return file.inPrompt ? changed : changed + " · " + String(localized: "not in front of \(botName) all the time")
    }
}

struct MemoryNoteLine: View {
    var file: MemoryFile

    var body: some View {
        let note = file.titled
        HStack(alignment: .firstTextBaseline, spacing: PanelMetrics.rowGap) {
            Image(systemName: "doc.text").font(.system(size: 11)).foregroundStyle(AcornColor.inkSecondary).accessibilityHidden(true)
                .frame(width: textScaled(PanelMetrics.rowIcon))
            VStack(alignment: .leading, spacing: 1) {
                Text(note.title).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                if let words = note.firstWords {
                    Text(words).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                }
            }
            Spacer(minLength: Space.s)
            RelativeTime(file.updatedAt).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
        }
        .groupRow(vertical: PanelMetrics.rowRoom)
        .contentShape(Rectangle())
    }
}
