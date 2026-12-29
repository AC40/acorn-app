import SwiftUI

enum SearchKind: String, CaseIterable, Sendable {
    case top, pages, meetings, routines, skills, settings, files, memory, messages

    var title: String {
        switch self {
        case .top: String(localized: "Bots and Actions")
        case .pages: String(localized: "Pages")
        case .meetings: String(localized: "Meetings")
        case .routines: String(localized: "Routines")
        case .skills: String(localized: "Skills")
        case .settings: String(localized: "Settings")
        case .files: String(localized: "Files")
        case .memory: String(localized: "Memory")
        case .messages: String(localized: "Messages")
        }
    }

    var prompt: String {
        switch self {
        case .top: String(localized: "Search bots and actions")
        case .messages: String(localized: "Search all messages")
        default: String(localized: "Search \(title.insideSentence)")
        }
    }
}

@MainActor
@Observable
final class AppSearch {
    struct Group: Identifiable {
        var kind: SearchKind
        var rows: [PaletteCommand]
        var hasMore: Bool
        var isCut: Bool
        var id: SearchKind { kind }
        fileprivate var score = 0
    }

    private(set) var groups: [Group] = []
    private(set) var searching = false
    private(set) var isOffline = false
    private(set) var error: AcornError?
    private(set) var only: SearchKind?
    @ObservationIgnored private var query = ""

    private static let few = 5, many = 50

    private struct Local {
        var pages: [Page] = [], meetings: [Meeting] = [], routines: [Routine] = [], skills: [Skill] = []
        var pageIndex = NameIndex([]), meetingIndex = NameIndex([]), routineIndex = NameIndex([]), skillIndex = NameIndex([])

        @MainActor init(_ store: AcornStore) {
            if store.has(.pages) { pages = store.pages }
            if store.has(.meetings) { meetings = store.meetings.meetings }
            if store.has(.routines) { routines = store.routines }
            if store.has(.skills) { skills = store.skills }
            pageIndex = NameIndex(pages.map { ($0.title, $0.name) })
            meetingIndex = NameIndex(meetings.map { ($0.shownTitle, "") })
            routineIndex = NameIndex(routines.map { ($0.name, store.bot($0.botId)?.name ?? "") })
            skillIndex = NameIndex(skills.map { ($0.name, $0.description) })
        }
    }
    @ObservationIgnored private var local: Local?

    private struct Remote {
        var hits: [SearchHit] = [], moreHits = false
        var files: [FileMatch] = [], moreFiles = false
        var memory: [MemoryFile] = [], moreMemory = false
        var meetings: [MeetingHit] = [], moreMeetings = false
    }
    @ObservationIgnored private var remote = Remote()

    private var limit: Int { only == nil ? Self.few : Self.many }

    func show(only kind: SearchKind?) { only = kind }

    func find(_ text: String, app: AppModel, store: AcornStore, commands: [PaletteCommand]?) {
        query = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else {
            local = nil
            remote = Remote()
            isOffline = false
            error = nil
            groups = only != nil ? [] : commands.map { [Group(kind: .top, rows: $0, hasMore: false, isCut: false)] } ?? []
            return
        }
        if local == nil { local = Local(store) }
        build(app: app, store: store, commands: commands)
    }

    func ask(app: AppModel, store: AcornStore, commands: @MainActor () -> [PaletteCommand]?) async {
        let text = query, only = only, limit = limit
        guard !SearchQuery(text).isEmpty else { searching = false; return }
        searching = true
        try? await Task.sleep(for: .milliseconds(200))
        guard !Task.isCancelled else { return }
        let api = store.api
        func wants(_ k: SearchKind) -> Bool { only == nil || only == k }
        let withFiles = wants(.files) && store.maySetUp, withMemory = wants(.memory) && store.maySetUp
        let withMeetings = wants(.meetings) && store.maySetUp && store.has(.meetings)
        async let messages = wants(.messages) ? Self.answer { try await api.search(text, limit: limit) } : .none
        async let files = withFiles ? Self.answer { try await api.findFiles(text, limit: limit) } : .none
        async let memory = withMemory ? Self.answer { try await api.findMemoryFiles(text, limit: limit) } : .none
        async let meetings = withMeetings ? Self.answer { try await api.searchMeetings(text, limit: limit) } : .none
        let (m, f, n, c) = await (messages, files, memory, meetings)
        guard !Task.isCancelled, text == query, only == self.only else { return }
        var r = Remote()
        if case .found(let p) = m { r.hits = p.hits; r.moreHits = p.hasMore }
        if case .found(let p) = f { r.files = p.hits; r.moreFiles = p.truncated }
        if case .found(let p) = n { r.memory = p.files; r.moreMemory = p.hasMore }
        if case .found(let p) = c { r.meetings = p.hits; r.moreMeetings = p.more }
        remote = r
        isOffline = m.isOffline || f.isOffline || n.isOffline || c.isOffline
        error = m.fault ?? f.fault ?? n.fault ?? c.fault
        searching = false
        build(app: app, store: store, commands: commands())
    }

    private enum Answer<T: Sendable>: Sendable {
        case found(T), none, offline, failed(AcornError)
        var isOffline: Bool { if case .offline = self { true } else { false } }
        var fault: AcornError? { if case .failed(let e) = self { e } else { nil } }
    }

    private static func answer<T: Sendable>(_ work: @Sendable () async throws -> T) async -> Answer<T> {
        do { return .found(try await work()) } catch {
            let e = AcornError.from(error)
            return e.isConnectivity ? .offline : .failed(e)
        }
    }

    private func build(app: AppModel, store: AcornStore, commands: [PaletteCommand]?) {
        guard let local else { return }
        let q = query
        var here: [Group] = []
        func add(_ kind: SearchKind, _ rows: [PaletteCommand], more: Bool = false, score: Int) {
            guard only == nil || only == kind, !rows.isEmpty else { return }
            let isLeft = more || rows.count > limit
            here.append(Group(kind: kind, rows: Array(rows.prefix(limit)), hasMore: only == nil && isLeft, isCut: only != nil && isLeft, score: score))
        }
        if let commands, only == nil || only == .top {
            let found = CommandPalette.matching(q, in: commands)
            add(.top, found, score: NameIndex(found.map { ($0.words, "") }).find(q).first?.score ?? 20)
        }
        let pages = local.pageIndex.find(q)
        add(.pages, pages.prefix(limit + 1).map { Self.row(local.pages[$0.at], app, store) }, score: pages.first?.score ?? 0)
        let skills = local.skillIndex.find(q)
        add(.skills, skills.prefix(limit + 1).map { Self.row(local.skills[$0.at], app) }, score: skills.first?.score ?? 0)
        let routines = local.routineIndex.find(q)
        add(.routines, routines.prefix(limit + 1).map { Self.row(local.routines[$0.at], app, store) }, score: routines.first?.score ?? 0)
        let settings = app.searchSettings(q, limit: limit + 1)
        add(.settings, settings.map { Self.row($0, app) },
            score: NameIndex(settings.prefix(1).map { ($0.title, "") }).find(q).first?.score ?? 40)

        let named = local.meetingIndex.find(q)
        var seen = Set<String>()
        var meetings: [PaletteCommand] = []
        for m in named.prefix(limit + 1).map({ local.meetings[$0.at] }) where seen.insert(m.id).inserted { meetings.append(Self.row(m, nil, app)) }
        for h in remote.meetings where seen.insert(h.meeting.id).inserted { meetings.append(Self.row(h.meeting, h, app)) }
        if !named.isEmpty { add(.meetings, meetings, more: remote.moreMeetings, score: named[0].score) }

        here = here.enumerated().sorted { ($1.element.score, $0.offset) < ($0.element.score, $1.offset) }.map(\.element)
        if named.isEmpty { add(.meetings, meetings, more: remote.moreMeetings, score: 0) }
        add(.files, remote.files.map { Self.row($0, app, store) }, more: remote.moreFiles, score: 0)
        add(.memory, remote.memory.map { Self.row($0, q, app, store) }, more: remote.moreMemory, score: 0)
        add(.messages, remote.hits.map { Self.row($0, q, app, store) }, more: remote.moreHits, score: 0)
        groups = here
    }

    private static func row(_ p: Page, _ app: AppModel, _ store: AcornStore) -> PaletteCommand {
        PaletteCommand(id: "page-" + p.id, title: p.title, subtitle: store.bot(p.botId)?.name,
                       icon: .symbol(p.format == .html ? "macwindow" : "doc.richtext", AcornColor.sky)) { app.open(page: p.id) }
    }

    private static func row(_ s: Skill, _ app: AppModel) -> PaletteCommand {
        PaletteCommand(id: "skill-" + s.name, title: "$" + s.name, subtitle: s.description, icon: .symbol("sparkles", AcornColor.moss)) { app.shownSkill = SkillRef(name: s.name) }
    }

    private static func row(_ r: Routine, _ app: AppModel, _ store: AcornStore) -> PaletteCommand {
        PaletteCommand(id: "routine-" + r.id, title: r.name, subtitle: [store.bot(r.botId)?.name, r.scheduleText].compactMap { $0 }.joined(separator: " · "),
                       icon: .symbol("clock.arrow.circlepath", AcornColor.sky)) { app.routineSheet = .detail(r.id) }
    }

    private static func row(_ e: SettingsEntry, _ app: AppModel) -> PaletteCommand {
        PaletteCommand(id: "setting-" + e.id, title: e.title, subtitle: e.path == e.title ? String(localized: "Settings") : e.path, icon: .symbol(e.symbol, AcornColor.inkSecondary)) { app.open(setting: e) }
    }

    private static func row(_ m: Meeting, _ hit: MeetingHit?, _ app: AppModel) -> PaletteCommand {
        let day = m.date.formatted(date: .abbreviated, time: .omitted)
        let words = hit.flatMap { $0.field == .title ? nil : $0.parts.map(\.text).joined() }
        return PaletteCommand(id: "found-meeting-" + m.id, title: m.shownTitle, subtitle: [day, words].compactMap { $0 }.joined(separator: " · "),
                              icon: .symbol("person.wave.2.fill", AcornColor.plum)) { app.open(meeting: m.id, atMs: hit?.atMs) }
    }

    private static func row(_ f: FileMatch, _ app: AppModel, _ store: AcornStore) -> PaletteCommand {
        let owner = switch f.root { case .shared: String(localized: "Shared"); case .bot(let id): store.bot(id)?.name ?? String(localized: "Bot") }
        return PaletteCommand(id: "file-" + f.id, title: f.entry.name.isolatedFileName, subtitle: f.entry.folder == "/" ? owner : owner + f.entry.folder,
                              icon: .symbol(FileIcon.symbol(name: f.entry.name, mime: f.entry.mimeType ?? "", isDir: f.entry.isDir), AcornColor.accent)) { app.open(file: f) }
    }

    private static func row(_ f: MemoryFile, _ q: String, _ app: AppModel, _ store: AcornStore) -> PaletteCommand {
        let note = f.titled, owner = f.shared ? String(localized: "All bots") : store.bot(f.botId)?.name
        return PaletteCommand(id: "memory-" + f.id, title: note.title, subtitle: [owner, note.firstWords].compactMap { $0 }.joined(separator: " · "),
                              icon: .symbol("books.vertical.fill", AcornColor.plum)) { app.open(memory: f, query: q) }
    }

    private static func row(_ h: SearchHit, _ q: String, _ app: AppModel, _ store: AcornStore) -> PaletteCommand {
        PaletteCommand(id: "hit-" + h.itemId, title: h.title(in: store),
                       icon: .blob(store.bot(h.botId)?.avatar ?? Avatar(colors: ["#A4988B", "#75695D", "#C9BBA9"], seed: 1)), hit: h) { app.open(hit: h, query: q) }
    }
}

extension AcornStore {
    func chats(matching text: String) -> [ChatEntry] {
        let all = chats
        return NameIndex(all.map { entry in
            switch entry {
            case .bot(let b): (b.name, b.role)
            case .group(let g): (g.name, members(of: g).map(\.name).joined(separator: " "))
            }
        }).find(text).map { all[$0.at] }
    }
}

public struct SkillRef: Identifiable, Hashable, Sendable {
    public var name: String
    public var id: String { name }
}

extension AppModel {
    func open(file f: FileMatch) {
        uncover()
        filesTarget = FilesTarget(root: f.root, path: f.entry.isDir ? f.entry.path : f.entry.folder, open: f.entry.isDir ? nil : f.entry)
        #if os(macOS)
        selection = .library(.files)
        #endif
    }

    func open(memory f: MemoryFile, query: String) {
        guard let bot = store?.bot(f.botId) ?? selectedBot ?? store?.bots.first else { return }
        memoryQuery = query
        openBotSettings(bot.id, .memory)
    }
}

#if os(iOS)
struct PhoneFound: View {
    var search: AppSearch
    fileprivate static let insets = EdgeInsets(top: 8, leading: 14, bottom: 8, trailing: 16)

    var body: some View {
        if let only = search.only {
            ListRowButton(ground: AcornColor.canvas, insets: Self.insets) { search.show(only: nil) } label: {
                Label("All Results", systemImage: "chevron.backward").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                    .accessibilityLabel("All results. Now only \(only.title.insideSentence)")
            }
        }
        ForEach(search.groups) { group in
            Section {
                ForEach(group.rows) { row in
                    ListRowButton(ground: AcornColor.canvas, insets: Self.insets, action: row.run) {
                        if let hit = row.hit { PhoneHitRow(hit: hit) } else { FoundRow(command: row) }
                    }
                }
                if group.hasMore {
                    Button("Show More") { search.show(only: group.kind) }
                        .buttonStyle(.acornLink(.acornCallout))
                        .accessibilityLabel("Show more \(group.kind.title.insideSentence)")
                        .modifier(PhoneFoundRow())
                }
                if group.isCut { SearchCutNote(count: group.rows.count).modifier(PhoneFoundRow()) }
            } header: {
                Text(group.kind.title).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
            }
            .listSectionSeparator(.hidden)
        }
        if search.isOffline { SearchOfflineNote().modifier(PhoneFoundRow()).listRowSeparator(.hidden) }
        if let error = search.error { ErrorMessageView(error).modifier(PhoneFoundRow()).listRowSeparator(.hidden) }
    }
}

private struct PhoneFoundRow: ViewModifier {
    func body(content: Content) -> some View {
        content.listRowBackground(AcornColor.canvas).listRowInsets(PhoneFound.insets)
    }
}
#endif

struct SearchCutNote: View {
    var count: Int
    var body: some View {
        Text("These are the first \(count). Type more to find the others.")
            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            .fixedSize(horizontal: false, vertical: true)
    }
}

struct SearchOfflineNote: View {
    var body: some View {
        Label("The server didn’t answer. Files, memory and messages are missing here.", systemImage: "wifi.slash")
            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            .fixedSize(horizontal: false, vertical: true)
    }
}

struct FoundRow: View {
    var command: PaletteCommand

    var body: some View {
        HStack(spacing: 10) {
            if case .symbol(let s, let tint) = command.icon { SymbolTile(s, tint: tint, size: 36) }
            VStack(alignment: .leading, spacing: 2) {
                Text(command.title).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(2)
                if let s = command.subtitle, !s.isEmpty { Text(s).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1) }
            }
            Spacer(minLength: 0)
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}
