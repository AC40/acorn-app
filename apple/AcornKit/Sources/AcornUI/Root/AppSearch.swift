import SwiftUI

// One search for the command palette (⌘K) and the search field of the
// iPhone's and iPad's list. What is on the device shows with the key press;
// what the server finds comes under it a moment later, so that nothing moves
// away from under the selected row.

/// What a found thing is. The order is that of the groups with equal matches.
enum SearchKind: String, CaseIterable, Sendable {
    /// Chats, and on the Mac and iPad also actions, open approvals and tasks.
    case top, pages, meetings, routines, skills, settings, files, memories, messages

    var title: String {
        switch self {
        case .top: String(localized: "Bots and Actions")
        case .pages: String(localized: "Pages")
        case .meetings: String(localized: "Meetings")
        case .routines: String(localized: "Routines")
        case .skills: String(localized: "Skills")
        case .settings: String(localized: "Settings")
        case .files: String(localized: "Files")
        case .memories: String(localized: "Memories")
        case .messages: String(localized: "Messages")
        }
    }

    /// The text in the empty field while only these are searched.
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
        /// "Show More" shows them.
        var hasMore: Bool
        /// There are more than can be shown.
        var isCut: Bool
        var id: SearchKind { kind }
        fileprivate var score = 0
    }

    private(set) var groups: [Group] = []
    private(set) var searching = false
    /// The server did not answer: only what is on the device was searched.
    private(set) var isOffline = false
    /// The server answered with a fault: "No results" would not be true.
    private(set) var error: AcornError?
    /// Only one kind, and more of it ("Show More").
    private(set) var only: SearchKind?
    @ObservationIgnored private var query = ""

    /// A few of each; one kind alone shows more.
    private static let few = 5, many = 50

    /// The names of what is on the device, made when a search begins.
    private struct Local {
        var pages: [Page] = [], meetings: [Meeting] = [], routines: [Routine] = [], skills: [Skill] = []
        var pageIndex = NameIndex([]), meetingIndex = NameIndex([]), routineIndex = NameIndex([]), skillIndex = NameIndex([])

        @MainActor init(_ store: AcornStore) {
            // What is turned off is not there.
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

    /// What the server found last.
    private struct Remote {
        var hits: [SearchHit] = [], moreHits = false
        var files: [FileMatch] = [], moreFiles = false
        var memories: [Memory] = [], moreMemories = false
        var meetings: [MeetingHit] = [], moreMeetings = false
    }
    @ObservationIgnored private var remote = Remote()

    private var limit: Int { only == nil ? Self.few : Self.many }

    /// Shows only one kind, or all again with nil.
    func show(only kind: SearchKind?) { only = kind }

    /// What is on the device, at once. `commands` are the rows of the palette
    /// (nil: the list shows its chats itself).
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

    /// Asks the server, after a short pause in typing.
    func ask(app: AppModel, store: AcornStore, commands: @MainActor () -> [PaletteCommand]?) async {
        let text = query, only = only, limit = limit
        guard !SearchQuery(text).isEmpty else { searching = false; return }
        searching = true
        try? await Task.sleep(for: .milliseconds(200))
        guard !Task.isCancelled else { return }
        let api = store.api
        func wants(_ k: SearchKind) -> Bool { only == nil || only == k }
        // A device that only chats may not look into folders and memories.
        let withFiles = wants(.files) && store.maySetUp, withMemories = wants(.memories) && store.maySetUp
        let withMeetings = wants(.meetings) && store.maySetUp && store.has(.meetings)
        async let messages = wants(.messages) ? Self.answer { try await api.search(text, limit: limit) } : .none
        async let files = withFiles ? Self.answer { try await api.findFiles(text, limit: limit) } : .none
        async let memories = withMemories ? Self.answer { try await api.findMemories(text, limit: limit) } : .none
        async let meetings = withMeetings ? Self.answer { try await api.searchMeetings(text, limit: limit) } : .none
        let (m, f, n, c) = await (messages, files, memories, meetings)
        // A newer search runs.
        guard !Task.isCancelled, text == query, only == self.only else { return }
        var r = Remote()
        if case .found(let p) = m { r.hits = p.hits; r.moreHits = p.hasMore }
        if case .found(let p) = f { r.files = p.hits; r.moreFiles = p.truncated }
        if case .found(let p) = n { r.memories = p.memories; r.moreMemories = p.hasMore }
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

    // MARK: Rows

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
            // On the scale of the other groups; letters that only lie in order count least.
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

        // One row for each meeting, with the best place in it.
        let named = local.meetingIndex.find(q)
        var seen = Set<String>()
        var meetings: [PaletteCommand] = []
        for m in named.prefix(limit + 1).map({ local.meetings[$0.at] }) where seen.insert(m.id).inserted { meetings.append(Self.row(m, nil, app)) }
        for h in remote.meetings where seen.insert(h.meeting.id).inserted { meetings.append(Self.row(h.meeting, h, app)) }
        if !named.isEmpty { add(.meetings, meetings, more: remote.moreMeetings, score: named[0].score) }

        here = here.enumerated().sorted { ($1.element.score, $0.offset) < ($0.element.score, $1.offset) }.map(\.element)
        if named.isEmpty { add(.meetings, meetings, more: remote.moreMeetings, score: 0) }
        add(.files, remote.files.map { Self.row($0, app, store) }, more: remote.moreFiles, score: 0)
        add(.memories, remote.memories.map { Self.row($0, q, app, store) }, more: remote.moreMemories, score: 0)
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
        // Not the id of a meeting that goes on now: that one is among the commands.
        return PaletteCommand(id: "found-meeting-" + m.id, title: m.shownTitle, subtitle: [day, words].compactMap { $0 }.joined(separator: " · "),
                              icon: .symbol("person.wave.2.fill", AcornColor.plum)) { app.open(meeting: m.id, atMs: hit?.atMs) }
    }

    private static func row(_ f: FileMatch, _ app: AppModel, _ store: AcornStore) -> PaletteCommand {
        let owner = switch f.root { case .shared: String(localized: "Shared"); case .bot(let id): store.bot(id)?.name ?? String(localized: "Bot") }
        return PaletteCommand(id: "file-" + f.id, title: f.entry.name.isolatedFileName, subtitle: f.entry.folder == "/" ? owner : owner + f.entry.folder,
                              icon: .symbol(FileIcon.symbol(name: f.entry.name, mime: f.entry.mimeType ?? "", isDir: f.entry.isDir), AcornColor.accent)) { app.open(file: f) }
    }

    private static func row(_ m: Memory, _ q: String, _ app: AppModel, _ store: AcornStore) -> PaletteCommand {
        PaletteCommand(id: "memory-" + m.id, title: m.content.replacingOccurrences(of: "\n", with: " "), subtitle: m.botId == nil ? String(localized: "All bots") : store.bot(m.botId)?.name,
                       icon: .symbol("books.vertical.fill", AcornColor.plum)) { app.open(memory: m, query: q) }
    }

    private static func row(_ h: SearchHit, _ q: String, _ app: AppModel, _ store: AcornStore) -> PaletteCommand {
        PaletteCommand(id: "hit-" + h.itemId, title: h.title(in: store),
                       icon: .blob(store.bot(h.botId)?.avatar ?? Avatar(colors: ["#A4988B", "#75695D", "#C9BBA9"], seed: 1)), hit: h) { app.open(hit: h, query: q) }
    }
}

extension AcornStore {
    /// Bots and groups by their name, then by the role or the members. Equal
    /// matches stay as they are in the list: the one that was active last first.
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

// MARK: - Opening what was found

/// A skill opened from the search.
public struct SkillRef: Identifiable, Hashable, Sendable {
    public var name: String
    public var id: String { name }
}

extension AppModel {
    /// Shows a found file on the Files page and opens it; a folder opens there.
    func open(file f: FileMatch) {
        uncover()
        filesTarget = FilesTarget(root: f.root, path: f.entry.isDir ? f.entry.path : f.entry.folder, open: f.entry.isDir ? nil : f.entry)
        #if os(macOS)
        selection = .library(.files)
        #endif
    }

    /// A bot's memory, with the search that found the entry. One that all
    /// bots share opens with the open bot.
    func open(memory m: Memory, query: String) {
        guard let bot = store?.bot(m.botId) ?? selectedBot ?? store?.bots.first else { return }
        memoryQuery = query
        openBotSettings(bot.id, .memory)
    }
}

// MARK: - Rows of the iPhone's list

#if os(iOS)
/// The found things under the chats in the list of the iPhone and the iPad.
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

/// Under the last hit when there are more than the list takes.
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
        Label("The server didn’t answer. Files, memories and messages are missing here.", systemImage: "wifi.slash")
            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// A found thing with its name over where it is.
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
