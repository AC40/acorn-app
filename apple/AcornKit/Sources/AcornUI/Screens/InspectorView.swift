import SwiftUI
import QuickLook

/// The bot inspector: card, brain, memory, routines, files.
public struct BotInspector: View {
    public var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    /// Nil until they are read.
    @State private var files: [FileEntry]?
    @State private var filesError: AcornError?
    @State private var previewURL: URL?
    #if os(iOS)
    /// On iPhone the page is pushed from the thread, so it presents the
    /// brain picker and the files itself (the message field is not on screen).
    @State private var showsBrainPicker = false
    @State private var showsFiles = false
    #endif

    public init(bot: Bot) { self.bot = bot }

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                #if os(macOS)
                // The toolbar and the thread already show the face and the
                // name; here only what they do not: what the bot is for and
                // what it is doing.
                InspectorSection(String(localized: "About"), action: store.setUp(String(localized: "Settings"), { app.botSettings = .init(botId: bot.id) })) {
                    if !bot.role.isEmpty {
                        Text(bot.role).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(3)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    HStack(spacing: 6) {
                        StatusDot(state: bot.status.state, size: 7)
                        Text(statusLine).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                    }
                }
                #else
                card
                #endif
                let tasks = store.openTasks(chat: bot.id)
                if !tasks.isEmpty {
                    InspectorSection(String(localized: "Tasks"), action: (String(localized: "All"), { app.selection = .library(.tasks); app.showTasksOnPhone() })) {
                        VStack(spacing: 0) {
                            ForEach(tasks) { TaskRow(task: $0).padding(.horizontal, -12) }
                        }
                    }
                }
                InspectorSection(String(localized: "Brain"), action: store.setUp(String(localized: "Change"), changeBrain)) {
                    HStack(spacing: 10) {
                        BrainSourceIcon(brain: bot.brain, size: 28)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(store.sourceName(for: bot.brain)).font(.acornCallout.weight(.semibold))
                            Text([store.modelName(for: bot.brain), bot.brain.options?.sorted { $0.key < $1.key }.map { "\($0.value)" }.joined(separator: ", ")]
                                .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                    }
                    StandInNote(bot: bot)
                }
                InspectorSection(String(localized: "Session")) { SessionRows(bot: bot) }
                if store.maySetUp {
                    InspectorSection(String(localized: "Memory"), action: (String(localized: "All"), { app.botSettings = .init(botId: bot.id, section: .memory) })) {
                        MemoryListView(botId: bot.id, limit: 5)
                    }
                }
                if store.chiefs[bot.id]?.settings.on == true && store.chiefs[bot.id]?.settings.hasWorkList == true {
                    InspectorSection(String(localized: "Open Work"), action: store.setUp(String(localized: "All"), { app.botSettings = .init(botId: bot.id, section: .chief) })) { InspectorWork(bot: bot) }
                }
                if store.has(.routines) {
                    InspectorSection(String(localized: "Routines"), action: (String(localized: "Edit"), { app.botSettings = .init(botId: bot.id, section: .routines) })) {
                        let list = store.routines(for: bot.id)
                        if list.isEmpty {
                            Text("No routines.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
                        }
                        ForEach(list) { r in
                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                Image(systemName: "clock").font(.system(size: 11)).foregroundStyle(r.enabled ? AcornColor.sky : AcornColor.inkTertiary)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(r.name).font(.acornCallout.weight(.medium)).foregroundStyle(r.enabled ? AcornColor.ink : AcornColor.inkTertiary)
                                    Text(r.scheduleText).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                                }
                                Spacer()
                                if let next = r.nextRunAt, r.enabled {
                                    Text(RoutineTiming.short(next)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                                }
                            }
                        }
                    }
                }
                if store.maySetUp {
                    InspectorSection(String(localized: "Files"), action: (String(localized: "Open"), openFiles)) {
                        if let filesError {
                            Text(filesError.message).font(.acornCallout).foregroundStyle(AcornColor.rust)
                        } else if files?.isEmpty == true {
                            Text("No files yet.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
                        }
                        ForEach((files ?? []).prefix(6)) { f in
                            Button { preview(f) } label: {
                                HStack(spacing: 8) {
                                    Image(systemName: FileIcon.symbol(name: f.name, mime: f.mimeType ?? "", isDir: f.isDir)).font(.system(size: 11)).foregroundStyle(AcornColor.inkSecondary).frame(width: textScaled(16))
                                    Text(f.name).font(.acornCallout).lineLimit(1).truncationMode(.middle)
                                    Spacer()
                                    if let m = f.modifiedAt { RelativeTime(m).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
                                }
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .disabled(f.isDir)
                        }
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
        // The view stays when another bot is chosen.
        .onChange(of: bot.id) { files = nil; filesError = nil }
        // Again when the bot goes from working to idle: a turn often leaves new files.
        .task(id: "\(bot.id) \(bot.status.state.isBusy)") {
            // Open work only adds to this page; the page of the chief says what went wrong.
            if store.chiefs[bot.id] == nil { try? await store.refreshChief(bot.id) }
            await loadFiles()
        }
    }

    private func loadFiles() async {
        do {
            files = try await store.api.files(root: .bot(bot.id), path: "/")
                .filter { !$0.name.hasPrefix(".") } // agent settings and caches
                // Newest first. The instruction files the server writes for
                // the agent before each turn are always "new": they go last.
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
        parts.append("@" + bot.handle)
        return parts.joined(separator: " · ")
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
            // Part of the page, so no glass: that is for what floats over it.
            if store.maySetUp {
                Button { app.botSettings = .init(botId: bot.id) } label: { Label("Settings", systemImage: "slider.horizontal.3") }
                    .buttonStyle(.acornSecondary(small: true))
                    .padding(.top, 4)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 8)
    }
    #endif
}
