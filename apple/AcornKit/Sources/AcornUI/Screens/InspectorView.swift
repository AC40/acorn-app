import SwiftUI
import QuickLook

public struct BotInspector: View {
    public var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var files: [FileEntry]?
    @State private var filesError: AcornError?
    @State private var previewURL: URL?
    @State private var memoryCount: Int?
    #if os(iOS)
    @State private var showsBrainPicker = false
    @State private var showsFiles = false
    #endif

    public init(bot: Bot) { self.bot = bot }

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Self.partGap) {
                #if os(macOS)
                head
                #else
                card
                #endif
                let tasks = store.openTasks(chat: bot.id)
                if !tasks.isEmpty {
                    let all = { app.selection = .library(.tasks); app.showTasksOnPhone() }
                    InspectorSection(String(localized: "Tasks"), link: PanelLink(String(localized: "All"), help: String(localized: "Show all tasks"), run: all),
                                     fold: PanelFold(id: "tasks", count: tasks.count, whenEmpty: "")) {
                        PanelList(items: tasks, all: PanelLink(String(localized: "All"), help: String(localized: "Show All \(tasks.count)"), run: all)) { TaskRow(task: $0, isBrief: true) }.id(bot.id)
                    }
                }
                #if os(iOS)
                InspectorSection(String(localized: "Brain"), link: store.setUp(PanelLink(String(localized: "Change"), help: String(localized: "Change the brain"), run: changeBrain))) {
                    HStack(spacing: 10) {
                        BrainSourceIcon(brain: bot.brain, size: 28)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(store.sourceName(for: bot.brain)).font(.acornCallout.weight(.semibold))
                            Text([store.modelName(for: bot.brain) ?? "", brainOptions].filter { !$0.isEmpty }.joined(separator: " · "))
                                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                    }
                    StandInNote(bot: bot)
                }
                InspectorSection(String(localized: "Session")) { SessionRows(bot: bot) }
                #endif
                if store.chiefs[bot.id]?.settings.on == true && store.chiefs[bot.id]?.settings.hasWorkList == true {
                    let count = store.chiefs[bot.id]?.work.open.count ?? 0
                    let all = { app.botSettings = .init(botId: bot.id, section: .chief) }
                    InspectorSection(String(localized: "Open Work"), link: store.setUp(PanelLink(String(localized: "All"), help: String(localized: "Show all open work"), run: all)),
                                     fold: PanelFold(id: "work", count: count, whenEmpty: String(localized: "Nothing open"))) {
                        InspectorWork(bot: bot, all: store.setUp(PanelLink(String(localized: "All"), help: String(localized: "Show All \(count)"), run: all))).id(bot.id)
                    }
                }
                if store.has(.routines) {
                    let list = store.routines(for: bot.id)
                    let all = { app.botSettings = .init(botId: bot.id, section: .routines) }
                    InspectorSection(String(localized: "Routines"), link: PanelLink(String(localized: "Edit"), help: String(localized: "Show all routines"), run: all),
                                     fold: PanelFold(id: "routines", count: list.count, whenEmpty: String(localized: "No routines"))) {
                        PanelList(items: list, all: PanelLink(String(localized: "Edit"), help: String(localized: "Show All \(list.count)"), run: all)) { RoutineLine(routine: $0) }.id(bot.id)
                    }
                }
                if store.maySetUp {
                    let allMemories = { app.botSettings = .init(botId: bot.id, section: .memory) }
                    InspectorSection(String(localized: "Memory"), link: PanelLink(String(localized: "All"), help: String(localized: "Show all memories"), run: allMemories),
                                     fold: PanelFold(id: "memory", count: memoryCount, whenEmpty: String(localized: "No memories yet"))) {
                        MemoryListView(partOf: bot.id, all: PanelLink(String(localized: "All"), help: String(localized: "Show All \(memoryCount ?? 0)"), run: allMemories)) { memoryCount = $0 }.id(bot.id)
                    }
                    InspectorSection(String(localized: "Files"), link: PanelLink(String(localized: "Open"), help: String(localized: "Open the files"), run: openFiles),
                                     fold: PanelFold(id: "files", count: filesError == nil ? files?.count : nil, whenEmpty: String(localized: "No files yet"))) {
                        if let filesError {
                            Text(filesError.message).font(.acornCallout).foregroundStyle(AcornColor.rust)
                        }
                        PanelList(items: files ?? [], all: PanelLink(String(localized: "Open"), help: String(localized: "Show All \(files?.count ?? 0)"), run: openFiles)) { f in
                            Button { preview(f) } label: { FileLine(file: f) }
                                .buttonStyle(.acornRow)
                                .disabled(f.isDir)
                        }
                        .id(bot.id)
                    }
                } else {
                    LimitedLine(String(localized: "This device may chat with \(bot.name), but not change it."))
                }
            }
            .padding(16)
            #if os(iOS)
            .frame(maxWidth: 640)
            .frame(maxWidth: .infinity)
            .heroContent()
            #endif
        }
        #if os(iOS)
        .background(AcornColor.page)
        .sheet(isPresented: $showsBrainPicker) {
            BrainPicker(current: bot.brain, botId: bot.id, onSelect: switchBrain, onClose: { showsBrainPicker = false })
                .acornPartSheet()
                .environment(store)
        }
        .navigationDestination(isPresented: $showsFiles) {
            FilesView(root: .bot(bot.id), lockedToBot: true)
        }
        #endif
        .filePreview($previewURL)
        .onChange(of: bot.id) { files = nil; filesError = nil; memoryCount = nil }
        .onChange(of: store.memoriesTick) { memoryCount = nil }
        .loads(id: "\(bot.id) \(bot.status.state.isBusy)") {
            if store.chiefs[bot.id] == nil { try? await store.refreshChief(bot.id) }
            await loadFiles()
        }
    }

    #if os(iOS)
    private static let partGap: CGFloat = 20
    #else
    private static let partGap: CGFloat = 18
    #endif

    private var brainOptions: String {
        bot.brain.options?.sorted { $0.key < $1.key }.map { "\($0.value)" }.joined(separator: ", ") ?? ""
    }

    private func loadFiles() async {
        do {
            files = try await store.api.files(root: .bot(bot.id), path: "/")
                .filter { !$0.name.hasPrefix(".") }
                .sorted {
                    let a = Self.generated.contains($0.name), b = Self.generated.contains($1.name)
                    if a != b { return b }
                    return ($0.modifiedAt ?? .distantPast) > ($1.modifiedAt ?? .distantPast)
                }
            filesError = nil
        } catch {
            let e = AcornError.from(error)
            if e.code != "cancelled" { filesError = e }
        }
    }

    private func preview(_ file: FileEntry) {
        Task {
            do { previewURL = try await FilePreviewLoader.load(entry: file, root: .bot(bot.id), api: store.api) } catch { store.report(error) }
        }
    }

    private func changeBrain() {
        #if os(iOS)
        showsBrainPicker = true
        #else
        app.showsBrainPickerFor = bot.id
        #endif
    }

    private func openFiles() {
        #if os(iOS)
        showsFiles = true
        #else
        app.showFiles(in: .bot(bot.id))
        #endif
    }

    #if os(iOS)
    private func switchBrain(_ brain: Brain) {
        guard brain != bot.brain else { return }
        Task {
            do { try await store.switchBrain(botId: bot.id, to: brain) } catch { store.report(error) }
        }
    }
    #endif

    private static let generated: Set<String> = ["AGENTS.md", "CLAUDE.md"]

    #if os(macOS)
    private var statusLine: String {
        var parts = [bot.status.detail ?? bot.status.state.label]
        if bot.status.queueLength > 0 { parts.append(String(localized: "\(bot.status.queueLength) queued")) }
        parts.append(bot.role.isEmpty ? "@" + bot.handle : bot.role)
        return parts.joined(separator: " · ")
    }

    private var head: some View {
        VStack(alignment: .leading, spacing: 4) {
            PanelFact {
                BlobView(avatar: bot.avatar, mood: BlobMood(bot.status)).frame(width: textScaled(PanelMetrics.icon), height: textScaled(PanelMetrics.icon))
            } words: {
                VStack(alignment: .leading, spacing: 1) {
                    Text(bot.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                    HStack(spacing: 5) {
                        StatusDot(state: bot.status.state, size: 7)
                        Text(statusLine).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                    }
                }
                .help(bot.role.isEmpty ? "@" + bot.handle : "\(bot.role) · @\(bot.handle)")
                .accessibilityElement(children: .combine)
            } control: {
                if store.maySetUp {
                    Button { app.botSettings = .init(botId: bot.id) } label: { Image(systemName: AppAction.botSettings.symbol) }
                        .buttonStyle(.acornIcon(size: PanelMetrics.control))
                        .help(AppAction.botSettings.hint(String(localized: "Configure \(bot.name)")))
                        .accessibilityLabel("Configure \(bot.name)")
                        .accessibilityIdentifier("panel.configure")
                }
            }
            .padding(.bottom, 4)
            PanelFact {
                BrainSourceIcon(brain: bot.brain, size: 24)
            } words: {
                let model = store.modelName(for: bot.brain) ?? "", source = store.sourceName(for: bot.brain)
                PanelFactLine(title: model.isEmpty ? source : model, detail: brainOptions)
                    .help([source, model, brainOptions].filter { !$0.isEmpty }.joined(separator: " · "))
                    .accessibilityElement(children: .combine)
            } control: {
                if store.maySetUp {
                    Button(action: changeBrain) { Image(systemName: "arrow.left.arrow.right") }
                        .buttonStyle(.acornIcon(size: PanelMetrics.control))
                        .help(AppAction.brain.hint(String(localized: "Change the brain")))
                        .accessibilityLabel("Change the brain")
                        .accessibilityIdentifier("panel.brain")
                }
            }
            StandInNote(bot: bot).padding(.leading, textScaled(PanelMetrics.icon) + PanelMetrics.gap)
            PanelFact {
                ContextRingMark(share: bot.context?.share ?? 0, tint: bot.context?.tint ?? AcornColor.accent, size: 18)
            } words: {
                sessionLine
            } control: {
                SessionMenu(bot: bot)
            }
        }
    }

    @ViewBuilder private var sessionLine: some View {
        let title = String(localized: "Session")
        if let context = bot.context {
            let full = context.percent.map { String(localized: "\($0) full") }
            ViewThatFits(in: .horizontal) {
                PanelFactLine(title: title, detail: [full, context.words].compactMap(\.self).joined(separator: " · ")).fixedSize()
                PanelFactLine(title: title, detail: full ?? context.words)
            }
            .help(context.words)
            .accessibilityElement(children: .combine)
        } else {
            PanelFactLine(title: title, detail: "").help(BotContext.notYet)
        }
    }
    #endif

    #if os(iOS)
    private var card: some View {
        VStack(spacing: 10) {
            BlobView(avatar: bot.avatar, mood: BlobMood(bot.status), touch: true).frame(width: 104, height: 104)
            Text(bot.name).font(.acornDisplay(26)).heroName()
            if !bot.role.isEmpty {
                Text(bot.role).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center).lineLimit(3)
            }
            HStack(spacing: 6) {
                StatusDot(state: bot.status.state, size: 7)
                Text(bot.status.detail ?? bot.status.state.label).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            if store.maySetUp {
                Button { app.botSettings = .init(botId: bot.id) } label: { Label("Configure", systemImage: AppAction.botSettings.symbol) }
                    .buttonStyle(.acornSecondary(small: true))
                    .padding(.top, 4)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 8)
    }
    #endif
}

struct RoutineLine: View {
    var routine: Routine

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: PanelMetrics.rowGap) {
            Image(systemName: "clock").font(.system(size: 11)).foregroundStyle(routine.enabled ? AcornColor.sky : AcornColor.inkTertiary)
                .frame(width: textScaled(PanelMetrics.rowIcon))
            VStack(alignment: .leading, spacing: 1) {
                Text(routine.name).font(.acornCallout.weight(.medium)).foregroundStyle(routine.enabled ? AcornColor.ink : AcornColor.inkTertiary).lineLimit(1)
                #if os(iOS)
                Text(routine.scheduleText).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                #endif
            }
            Spacer(minLength: 8)
            if let next = routine.nextRunAt, routine.enabled {
                Text(RoutineTiming.short(next)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
            } else if !routine.enabled {
                Text("Off").font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
            }
        }
        .groupRow(vertical: PanelMetrics.rowRoom)
        .help(routine.scheduleText)
        .accessibilityElement(children: .combine)
    }
}

struct FileLine: View {
    var file: FileEntry

    var body: some View {
        HStack(spacing: PanelMetrics.rowGap) {
            Image(systemName: FileIcon.symbol(name: file.name, mime: file.mimeType ?? "", isDir: file.isDir)).font(.system(size: 11)).foregroundStyle(AcornColor.inkSecondary)
                .frame(width: textScaled(PanelMetrics.rowIcon))
            Text(file.name).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
            Spacer(minLength: 8)
            if let m = file.modifiedAt { RelativeTime(m).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
        }
        .groupRow(vertical: PanelMetrics.rowRoom)
        .contentShape(Rectangle())
    }
}
