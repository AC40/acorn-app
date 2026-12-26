import SwiftUI

/// A bot's memories: search, add, pin, edit, forget.
public struct MemoryListView: View {
    var botId: String
    var limit: Int?
    @Environment(AcornStore.self) private var store
    @State private var memories: [Memory] = []
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @Environment(\.undoHost) private var undoHost
    @State private var query = ""
    @State private var newText = ""
    @State private var loading = true
    @State private var error: AcornError?
    @State private var editing: Memory?
    /// Which memories are always in front of the bot. Nil until it is read.
    @State private var reach: MemoryReach?
    /// New in the last week.
    @State private var learned: [Learned] = []
    @State private var forgets = false
    @State private var imports = false

    public init(botId: String, limit: Int? = nil) {
        self.botId = botId
        self.limit = limit
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if limit == nil {
                Text("What this bot remembers across conversations and brains. It saves memories itself; you can add, pin and forget them.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).acornPageNote()
                if let reach, !reach.leftOut.isEmpty, let bot = store.bot(botId) {
                    MemoryReachCard(botName: bot.name, reach: reach, memories: memories, onPin: pin, onEdit: { editing = $0 }, onSearchOnly: searchOnly, onForget: delete) {
                        app.open(bot: bot.id)
                        app.composerTypeAhead = MemoryReachCard.request(reach.leftOut.count)
                        app.composerFocusToken += 1
                        app.botSettings = nil
                        dismiss()
                    }
                }
                if !learned.isEmpty, query.isEmpty, let bot = store.bot(botId) {
                    LearnedCard(botName: bot.name, learned: learned, onEdit: { editing = $0 }, onForget: delete)
                }
                #if os(macOS)
                SearchField(String(localized: "Search memories"), text: $query)
                #endif
                HStack {
                    TextField("Teach \(store.bot(botId)?.name ?? String(localized: "the bot")) something…", text: $newText).textFieldStyle(.plain).onSubmit(add)
                    Button("Add", action: add).buttonStyle(.acornPrimary(small: true)).disabled(newText.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                .groupRow(vertical: 9)
                .acornField()
            }
            if let error { ErrorMessageView(error) }
            if loading && memories.isEmpty {
                SkeletonRows(count: 3, avatar: false)
            } else if memories.isEmpty {
                Text(query.isEmpty ? "No memories yet." : "Nothing matches.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
            } else {
                let shown = limit.map { Array(memories.prefix($0)) } ?? memories
                VStack(spacing: 0) {
                    ForEach(Array(shown.enumerated()), id: \.element.id) { idx, m in
                        if idx > 0 { RowDivider(inset: 34) }
                        MemoryRow(memory: m, compact: limit != nil, isLeftOut: reach?.leftOut.contains { $0.id == m.id } ?? false) { pin(m) } onEdit: { editing = m } onDelete: { delete(m) }
                    }
                }
                .modifier(MemoryGround(isPart: limit != nil))
            }
            if limit == nil {
                ViewThatFits(in: .horizontal) { HStack(spacing: 8) { ends }; VStack(alignment: .leading, spacing: 8) { ends } }
            }
        }
        #if os(iOS)
        .modifier(PageSearch(isOn: limit == nil, text: $query, prompt: String(localized: "Search memories")))
        #endif
        // Opened from a search hit: the same words.
        .onAppear { if limit == nil, let q = app.memoryQuery { query = q; app.memoryQuery = nil } }
        .task(id: botId + "\n" + query) {
            if memories.first.map({ $0.botId != nil && $0.botId != botId }) ?? false { memories = []; loading = true }
            if !query.isEmpty { try? await Task.sleep(for: .milliseconds(250)) }
            await load()
        }
        // The bot may have saved something during its turn.
        .onChange(of: store.bot(botId)?.status.state.isBusy) { _, busy in
            if busy == false { Task { await load() } }
        }
        // An undo brought one back.
        .onChange(of: store.memoriesTick) { Task { await load() } }
        .sheet(item: $editing) { m in MemoryEditSheet(memory: m) { updated in replace(updated) } }
        .sheet(isPresented: $imports) { MemoryImportSheet(botId: botId) }
        .sheet(isPresented: $forgets) { ForgetSheet(botId: botId, botName: store.bot(botId)?.name ?? String(localized: "The bot")) { Task { await load() } } }
    }

    @ViewBuilder private var ends: some View {
        if store.maySetUp {
            Button("Import From Another Assistant…") { imports = true }.buttonStyle(.acornSecondary(small: true))
                .accessibilityIdentifier("memory.importButton")
        }
        Button("Forget Something…") { forgets = true }.buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
            .accessibilityHint("Takes words out of all that this bot reads")
    }

    func load() async {
        do {
            let list = try await store.api.memories(bot: botId, query: query)
            memories = list.sorted { ($0.pinned ? 0 : 1, $0.kind == .core ? 0 : 1, $1.updatedAt) < ($1.pinned ? 0 : 1, $1.kind == .core ? 0 : 1, $0.updatedAt) }
            loading = false
            error = nil
            await loadReach()
        } catch {
            let e = AcornError.from(error)
            // Another bot or another search took its place, and loads now.
            if e.code == "cancelled" { return }
            self.error = e
            loading = false
        }
    }

    private func loadReach() async {
        guard limit == nil else { return }
        do {
            let (now, new) = try await (store.api.memoryReach(bot: botId), store.api.learned(bot: botId))
            if now != reach { reach = now }
            if new != learned { learned = new }
        } catch {
            let e = AcornError.from(error)
            if e.code != "cancelled" { self.error = e }
        }
    }

    /// Stays in the memory, but is no longer meant to be there all the time.
    func searchOnly(_ m: Memory) {
        Task {
            do { replace(try await store.api.updateMemory(m.id, MemoryPatch(pinned: false, kind: .fact))) } catch { self.error = AcornError.from(error) }
        }
    }

    func add() {
        let text = newText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        newText = ""
        Task {
            do { _ = try await store.api.addMemory(bot: botId, MemoryInput(content: text, kind: .fact)) } catch {
                self.error = AcornError.from(error)
                return
            }
            Haptics.success()
            // A search shows it only when it matches.
            await load()
        }
    }

    func pin(_ m: Memory) {
        Task {
            do { replace(try await store.api.updateMemory(m.id, MemoryPatch(pinned: !m.pinned))) } catch { self.error = AcornError.from(error) }
        }
    }

    func delete(_ m: Memory) {
        Task {
            do { try await app.delete(.memory(m), host: undoHost); memories.removeAll { $0.id == m.id }; await loadReach() } catch { self.error = AcornError.from(error) }
        }
    }

    func replace(_ m: Memory) {
        if let i = memories.firstIndex(where: { $0.id == m.id }) { memories[i] = m }
        Task { await loadReach() }
    }
}

/// The newest memories on the iPhone's bot page stand in the group of that
/// page: no second box in it.
private struct MemoryGround: ViewModifier {
    var isPart: Bool
    func body(content: Content) -> some View {
        #if os(iOS)
        if isPart { content.environment(\.groupInset, 0) } else { content.acornGroup() }
        #else
        content.acornSurface()
        #endif
    }
}

struct MemoryRow: View {
    @Environment(AcornStore.self) private var store: AcornStore?
    var memory: Memory
    var compact: Bool
    /// It should always be there but has no room.
    var isLeftOut = false
    var onPin: () -> Void
    var onEdit: () -> Void
    var onDelete: () -> Void

    /// How the bot comes to it.
    private var reach: String {
        guard memory.pinned || memory.kind == .core else { return memory.kind == .episode ? String(localized: "What happened, found by search") : String(localized: "Found by search") }
        return isLeftOut ? String(localized: "No room, found by search") : memory.pinned ? String(localized: "Pinned, always there") : String(localized: "Key memory, always there")
    }

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: memory.pinned ? "pin.fill" : memory.kind == .core ? "star.fill" : memory.kind == .episode ? "calendar" : "circle.fill")
                .font(.system(size: memory.kind == .fact && !memory.pinned ? 5 : 10))
                .foregroundStyle(memory.pinned ? AcornColor.accent : memory.kind == .core ? AcornColor.amber : AcornColor.inkTertiary)
                .frame(width: textScaled(14), height: textScaled(16))
            VStack(alignment: .leading, spacing: 3) {
                let words = MarkdownCache.shared.attributed(memory.content)
                Group {
                    if compact { Text(words).lineLimit(2).fixedSize(horizontal: false, vertical: true) } else { FoldingText(words) }
                }
                .font(.acornCallout).foregroundStyle(AcornColor.ink)
                if !compact {
                    Text("\(reach) · \(memory.savedBy(store?.bot(memory.botId)?.name)) · \(memory.updatedAt.shortRelative)")
                        .font(.acornMicro).foregroundStyle(isLeftOut ? AcornColor.amber : AcornColor.inkSecondary)
                }
            }
            Spacer(minLength: 0)
        }
        .groupRow(vertical: 9)
        .contentShape(Rectangle())
        .contextMenu {
            Button(memory.pinned ? "Unpin" : "Pin", systemImage: "pin", action: onPin)
            Button("Edit…", systemImage: "pencil", action: onEdit)
            Divider()
            Button("Forget", systemImage: "trash", role: .destructive, action: onDelete)
        }
    }
}

struct MemoryEditSheet: View {
    var memory: Memory
    var onSave: (Memory) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(String(localized: "Edit Memory"), size: CGSize(width: 520, height: 400),
                      confirm: SheetConfirm(String(localized: "Save"), disabled: text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) {
            Task {
                do { onSave(try await store.api.updateMemory(memory.id, MemoryPatch(content: text))); dismiss() } catch { self.error = AcornError.from(error) }
            }
        }) {
            Form {
                FormTextArea(String(localized: "Memory (one)", defaultValue: "Memory"), text: $text, lines: 3...10)
                Text(text.count == memory.content.count ? "\(text.count.formatted()) characters" : "\(text.count.formatted()) characters, before \(memory.content.count.formatted())")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                if let error { ErrorMessageView(error) }
            }
            .formStyle(.grouped)
            .onAppear { text = memory.content }
        }
    }
}
