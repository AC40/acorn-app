import AcornBlob
import AcornKit
import SwiftUI
import UniformTypeIdentifiers

/// Library › Meetings: send a bot to a call, what goes on now, what comes up,
/// and what was said before.
struct MeetingsView: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var query = ""
    @State private var botFilter: String?
    @State private var hits: [MeetingHit] = []
    @State private var searching = false
    @State private var searchError: AcornError?
    @State private var showsAllUpcoming = false
    @State private var picksFile = false
    @State private var dropping = false
    /// The row that the arrow keys chose, from the search field.
    @State private var marked: String?
    @FocusState private var searchFocused: Bool

    private var meetings: MeetingStore { store.meetings }
    private var isSearching: Bool { !query.trimmingCharacters(in: .whitespaces).isEmpty }

    var body: some View {
        ScrollViewReader { proxy in
            page.onChange(of: marked) { _, id in if let id { proxy.scrollTo(id) } }
        }
    }

    private var page: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 22) {
                #if os(macOS)
                PageHeader(String(localized: "Meetings")) {
                    newMenu.buttonStyle(.acornSecondary(small: true))
                }
                #endif
                content
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .center))
            .animation(Motion.standard, value: Shape(meetings, app.recordings))
        }
        .scrollDismissesKeyboard(.interactively)
        .background(AcornColor.page)
        .overlay { if dropping { AudioDropHint() } }
        .dropDestination(for: URL.self) { urls, _ in
            let sound = urls.filter(AudioFile.isAudio)
            for u in sound { add(u) }
            return !sound.isEmpty
        } isTargeted: { dropping = $0 }
        .task { await refresh() }
        .task(id: meetings.upcomingTick) { await meetings.loadUpcoming() }
        .refreshable {
            await meetings.load()
            await meetings.loadUpcoming(refresh: true)
        }
        .task(id: Search(text: query, bot: botFilter)) { await search() }
        .fileImporter(isPresented: $picksFile, allowedContentTypes: AudioFile.types, allowsMultipleSelection: true) { r in
            switch r {
            case .success(let urls): for u in urls { add(u) }
            case .failure(let e): store.report(e)
            }
        }
        .navigationTitle("Meetings")
        #if os(iOS)
        .acornSearch($query, prompt: String(localized: "Search meetings and what was said"))
        .toolbar { ToolbarItem(placement: .primaryAction) { newMenu } }
        #endif
        .onChange(of: app.meetingFindToken) { searchFocused = true }
        .accessibilityIdentifier("meetings.page")
    }

    /// What makes the page move: rows that come and go, not their words.
    private struct Shape: Equatable {
        var now: [String], states: [MeetingState], jobs: [String]
        @MainActor init(_ m: MeetingStore, _ d: RecordingDesk) {
            now = m.now.map(\.id)
            states = m.now.map(\.state)
            jobs = d.visible.map(\.id)
        }
    }

    private func refresh() async {
        await meetings.load()
        if meetings.setup == nil { await meetings.loadSetup() }
        await meetings.loadUpcoming()
    }

    // MARK: Parts

    @ViewBuilder private var content: some View {
        #if os(macOS)
        // On the Mac the search is on the page; the iPhone has it in the bar.
        if !meetings.meetings.isEmpty || isSearching {
            HStack(spacing: 8) {
                SearchField(String(localized: "Search meetings and what was said"), text: $query).focused($searchFocused).frame(maxWidth: textScaled(340))
                    .onKeyPress(.downArrow) { mark(1) }
                    .onKeyPress(.upArrow) { mark(-1) }
                    .onSubmit { openMarked() }
                    .onChange(of: query) { marked = nil }
                    .onChange(of: searchFocused) { _, on in if !on { marked = nil } }
                    .accessibilityIdentifier("meetings.search")
                botMenu
                Spacer(minLength: 0)
            }
        }
        #endif
        if isSearching {
            results
        } else {
            if !isBlank { SendBotBox() }
            JobRows()
            nowPart
            upcomingPart
            pastPart
        }
    }

    /// Nothing at all yet: the page explains itself.
    private var isBlank: Bool { meetings.hasLoaded && meetings.meetings.isEmpty && meetings.upcoming.isEmpty && app.recordings.visible.isEmpty && botFilter == nil }

    @ViewBuilder private var nowPart: some View {
        let now = meetings.now.filter { botFilter == nil || $0.botId == botFilter }
        if !now.isEmpty {
            part(String(localized: "Now")) {
                VStack(spacing: 10) {
                    ForEach(now) { m in LiveMeetingCard(meeting: m).transition(.reveal) }
                }
            }
        }
    }

    @ViewBuilder private var upcomingPart: some View {
        let list = coming
        if !list.isEmpty {
            let shown = showsAllUpcoming ? list : Array(list.prefix(4))
            part(String(localized: "Coming up"), trailing: { calendarNote }) {
                VStack(spacing: 0) {
                    ForEach(Array(shown.enumerated()), id: \.element.id) { i, e in
                        if i > 0 { RowDivider(inset: 12) }
                        switch e {
                        case .event(let u): UpcomingRow(event: u)
                        case .planned(let m): PlannedRow(meeting: m)
                        }
                    }
                    if list.count > shown.count {
                        RowDivider(inset: 12)
                        Button("Show \(list.count - shown.count) More") { Motion.toggle(opening: true) { showsAllUpcoming = true } }
                            .buttonStyle(.acornLink(.acornCallout))
                            .groupRow(vertical: 12).frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .acornGroup()
            }
        } else if let e = meetings.upcomingError, !isBlank {
            part(String(localized: "Coming up")) { ErrorMessageView(e, retry: { Task { await meetings.loadUpcoming(refresh: true) } }) }
        } else if meetings.hasLoadedUpcoming, !isBlank {
            if !meetings.sources.contains(where: \.isConnected) {
                HintRow(symbol: "calendar.badge.plus", title: String(localized: "See your next calls here"), message: String(localized: "Add your calendar, and a bot can join its calls by itself."), action: String(localized: "Add a Calendar")) {
                    app.openMeetingSettings(String(localized: "Calendars"))
                }
            } else {
                part(String(localized: "Coming up"), trailing: { calendarNote }) {
                    Text("No calls in the next 7 days.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).padding(.leading, 4)
                }
            }
        }
    }

    enum Coming: Identifiable {
        case event(UpcomingMeeting), planned(Meeting)
        var id: String { switch self { case .event(let e): e.id; case .planned(let m): m.id } }
        var date: Date { switch self { case .event(let e): e.start; case .planned(let m): m.date } }
    }

    private var coming: [Coming] {
        let events = meetings.upcoming.filter { $0.end > Date() }
        let ids = Set(events.map(\.id))
        let planned = meetings.planned.filter { m in (m.eventId.map { !ids.contains($0) } ?? true) && (botFilter == nil || m.botId == botFilter) }
        // One with a bot in it already shows under "Now".
        let now = Set(meetings.now.map(\.id))
        return (events.filter { !now.contains($0.meetingId ?? "") }.map(Coming.event) + planned.map(Coming.planned)).sorted { $0.date < $1.date }
    }

    @ViewBuilder private var calendarNote: some View {
        if meetings.isReadingCalendars {
            ProgressView().controlSize(.small)
        } else if let e = meetings.upcomingError {
            Button { Task { await meetings.loadUpcoming(refresh: true) } } label: {
                Label("Not up to date", systemImage: "exclamationmark.triangle.fill").font(.acornCaption)
            }
            .buttonStyle(.acornLink(tint: AcornColor.amber)).help(e.message)
        } else if let bad = meetings.sources.first(where: \.isBroken) {
            Button { app.openMeetingSettings(String(localized: "Calendars")) } label: {
                Label("\(bad.name) can't be read", systemImage: "exclamationmark.triangle.fill").font(.acornCaption)
            }
            .buttonStyle(.acornLink(tint: AcornColor.amber)).help(bad.problem ?? "")
        } else if !meetings.sources.contains(where: \.isConnected) {
            Button("Connect a Calendar…") { app.openMeetingSettings(String(localized: "Calendars")) }
                .buttonStyle(.acornLink(tint: AcornColor.inkSecondary))
        }
    }

    @ViewBuilder private var pastPart: some View {
        let past = shownPast
        if !meetings.hasLoaded {
            if let e = meetings.error { ErrorMessageView(e, retry: { Task { await refresh() } }) } else { SkeletonRows(count: 4) }
        } else if isBlank {
            FirstMeeting(record: app.recordings.recorder != nil) { picksFile = true }
        } else {
            if past.isEmpty, botFilter != nil {
                HStack {
                    if !meetings.hasMore { Text("No meetings with this bot.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary) }
                    Spacer(minLength: 8)
                    phoneBotMenu
                }
            }
            ForEach(Self.days(past), id: \.day) { d in
                part(d.day.dayName, trailing: { if d.isFirst { phoneBotMenu } }) {
                    LazyVStack(spacing: 0) {
                        ForEach(Array(d.meetings.enumerated()), id: \.element.id) { i, m in
                            if i > 0 { RowDivider(inset: 54) }
                            MeetingEntry(meeting: m).chosen(marked == m.id).id(m.id)
                        }
                    }
                    .acornGroup()
                }
            }
            if meetings.hasMore {
                if let e = meetings.error {
                    ErrorMessageView(e, retry: { Task { await meetings.loadMore() } })
                } else {
                    HStack { Spacer(); ProgressView().controlSize(.small); Spacer() }
                        .padding(.vertical, 8)
                        // All that was read counts: a page can have nothing of the bot that is shown.
                        .task(id: meetings.meetings.count) { await meetings.loadMore() }
                }
            }
        }
    }

    private var shownPast: [Meeting] { meetings.past.filter { botFilter == nil || $0.botId == botFilter } }

    struct Day { var day: Date; var isFirst: Bool; var meetings: [Meeting] }

    static func days(_ list: [Meeting]) -> [Day] {
        var out: [Day] = []
        for m in list {
            let day = Calendar.current.startOfDay(for: m.date)
            if out.last?.day == day { out[out.count - 1].meetings.append(m) } else { out.append(Day(day: day, isFirst: out.isEmpty, meetings: [m])) }
        }
        return out
    }

    private func part(_ title: String, @ViewBuilder trailing: () -> some View = { EmptyView() }, @ViewBuilder content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(title).acornSectionLabel().accessibilityAddTraits(.isHeader)
                Spacer(minLength: 8)
                trailing()
            }
            .padding(.horizontal, 4)
            content()
        }
    }

    // MARK: Search

    private struct Search: Equatable { var text: String; var bot: String? }

    /// The rows the arrow keys go through: what was found, else all meetings.
    private var keyRows: [String] { isSearching ? hits.map(\.id) : shownPast.map(\.id) }

    private func mark(_ by: Int) -> KeyPress.Result {
        let rows = keyRows
        guard !rows.isEmpty else { return .ignored }
        guard let i = marked.flatMap(rows.firstIndex(of:)) else {
            if by > 0 { marked = rows[0] }
            return by > 0 ? .handled : .ignored
        }
        marked = i + by < 0 ? nil : rows[min(i + by, rows.count - 1)]
        return .handled
    }

    /// Return opens the chosen row; in a search without a choice, the first.
    private func openMarked() {
        guard let id = marked ?? (isSearching ? hits.first?.id : nil) else { return }
        if isSearching, let h = hits.first(where: { $0.id == id }) { app.open(meeting: h.meeting.id, atMs: h.atMs) } else if !isSearching { app.open(meeting: id) }
    }

    private func search() async {
        let text = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { hits = []; searchError = nil; return }
        searching = true
        defer { if !Task.isCancelled { searching = false } }
        try? await Task.sleep(for: .milliseconds(220))
        guard !Task.isCancelled else { return }
        do {
            let found = try await meetings.search(text, botId: botFilter)
            guard !Task.isCancelled else { return }
            hits = found
            searchError = nil
        } catch {
            guard !Task.isCancelled else { return }
            // Without a connection: what is here, by title and summary.
            hits = meetings.meetings.filter { (botFilter == nil || $0.botId == botFilter) && ($0.title + " " + $0.notes.summary).localizedCaseInsensitiveContains(text) }
                .map { MeetingHit(meeting: $0, field: .title, snippet: $0.notes.summary) }
            searchError = AcornError.from(error)
        }
    }

    @ViewBuilder private var results: some View {
        if let searchError {
            if hits.isEmpty { ErrorMessageView(searchError) } else {
                Text("Only titles and summaries on this device were searched. \(searchError.message)").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        if !hits.isEmpty {
            VStack(spacing: 0) {
                ForEach(Array(hits.enumerated()), id: \.element.id) { i, h in
                    if i > 0 { RowDivider(inset: 54) }
                    Button { app.open(meeting: h.meeting.id, atMs: h.atMs) } label: { HitRow(hit: h) }.buttonStyle(.acornRow).chosen(marked == h.id).id(h.id)
                }
            }
            .acornGroup()
            .opacity(searching ? 0.6 : 1)
        } else if searchError == nil {
            if searching { SkeletonRows(count: 3) } else {
                Text("Nothing found. Try another word.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).padding(.vertical, 12)
            }
        }
    }

    // MARK: Menus

    private var botsWithMeetings: [Bot] {
        let ids = Set(meetings.meetings.map(\.botId))
        return store.bots.filter { ids.contains($0.id) }
    }

    @ViewBuilder private var botMenu: some View {
        if botsWithMeetings.count > 1 || botFilter != nil {
            Menu {
                Picker("Bot", selection: $botFilter) {
                    Text("All bots").tag(String?.none)
                    ForEach(botsWithMeetings) { b in Text(b.name).tag(Optional(b.id)) }
                }
                .pickerStyle(.inline)
            } label: {
                Chip(store.bot(botFilter)?.name ?? String(localized: "All bots"), icon: "line.3.horizontal.decrease", isOn: botFilter != nil)
            }
            .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
            .accessibilityLabel("Filter by bot")
        }
    }

    @ViewBuilder private var phoneBotMenu: some View {
        #if os(iOS)
        botMenu
        #endif
    }

    private var newMenu: some View {
        Menu {
            Button("Send a Bot to a Call…", systemImage: "phone.arrow.up.right") { app.meetingSheet = .sendBot("") }
            if app.recordings.recorder != nil {
                Button(app.recordings.canRecord(.mac) ? "Record a Call or Talk…" : "Record a Talk…", systemImage: "record.circle") { app.meetingSheet = .record }
                    .disabled(app.recordings.isRecording)
            }
            Button("Add an Audio File…", systemImage: "waveform.badge.plus") { picksFile = true }
            Divider()
            Button("Meeting Settings…", systemImage: "gearshape") { app.openMeetingSettings() }
        } label: {
            #if os(macOS)
            Label("New", systemImage: "plus")
            #else
            Image(systemName: "plus")
            #endif
        }
        .menuIndicator(.hidden)
        #if os(macOS)
        .menuStyle(.button).fixedSize()
        #endif
        .accessibilityLabel("New meeting")
        .accessibilityIdentifier("meetings.new")
    }

    private func add(_ url: URL) {
        Task { await AudioFile.add(url, app: app, store: store) }
    }
}

private extension View {
    /// The row that return opens.
    func chosen(_ on: Bool) -> some View {
        background { if on { RoundedRectangle(cornerRadius: Radius.m, style: .continuous).fill(AcornColor.accentSoft).padding(4) } }
            .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// A row that opens a meeting, with its menu.
private struct MeetingEntry: View {
    var meeting: Meeting
    @Environment(AppModel.self) private var app

    var body: some View {
        Button { app.open(meeting: meeting.id) } label: { MeetingRow(meeting: meeting) }
            .buttonStyle(.acornRow)
            .contextMenu {
                Button("Open", systemImage: "arrow.up.forward.square") { app.open(meeting: meeting.id) }
                Button("Copy Link", systemImage: "link") { Clipboard.copy("acorn://meeting/\(meeting.id)") }
                Divider()
                Button("Delete", systemImage: "trash", role: .destructive) { app.deleteAtOnce(.meeting(meeting)) }
            }
            .accessibilityIdentifier("meeting.\(meeting.id)")
    }
}

/// Where a search found something, with the words.
private struct HitRow: View {
    var hit: MeetingHit

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            MeetingIcon(meeting: hit.meeting)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(hit.meeting.shownTitle).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink).roomyLines(1)
                    Spacer(minLength: 6)
                    Text(hit.meeting.date.shortRelative).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                if hit.field != .title || !hit.snippet.isEmpty {
                    Text(MeetingMarks.text(hit.parts)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).roomyLines(2)
                }
                if hit.field != .title {
                    Label(hit.atMs.map { String(localized: "Said at \(MeetingTime.clock(ms: $0))") } ?? String(localized: "In the notes"), systemImage: hit.atMs == nil ? "doc.text" : "play.circle")
                        .font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.accent)
                }
            }
        }
        .groupRow(vertical: 10)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Now

/// A call that goes on: its state, its time, and the way out.
struct LiveMeetingCard: View {
    var given: Meeting
    @Environment(AppModel.self) private var app
    @State private var narrow = false

    init(meeting: Meeting) { given = meeting }
    private var meeting: Meeting { app.recordings.asHere(given) }

    var body: some View {
        // "Take the Bot Out" is long: on a narrow page it stands below the name.
        let layout = narrow && meeting.state.isLive ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10)) : AnyLayout(HStackLayout(spacing: 12))
        layout {
            Button { app.open(meeting: meeting.id) } label: {
                HStack(spacing: 12) {
                    MeetingIcon(meeting: meeting, size: 34)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(meeting.shownTitle).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink).roomyLines(1)
                        HStack(spacing: 5) {
                            if meeting.state.isLive { LiveDot(state: meeting.state) }
                            Text(meeting.state == .live ? String(localized: "Live") : meeting.stateWords)
                            if meeting.state.isLive { Text("·"); MeetingClock(meeting: meeting) }
                            if !meeting.place.isEmpty { Text("· " + meeting.place) }
                        }
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).roomyLines(1)
                    }
                    Spacer(minLength: 0)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.acornRow(inset: -6))
            .accessibilityElement(children: .combine)
            LiveControls(meeting: meeting)
        }
        .groupRow(vertical: 12)
        .onGeometryChange(for: Bool.self) { $0.size.width < 400 * TextScale.current } action: { narrow = $0 }
        .acornSurface(stroke: meeting.state.tint.opacity(0.35))
    }
}

/// Take the bot out, or pause and stop an own recording.
struct LiveControls: View {
    var meeting: Meeting
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var leaving = false
    @State private var ends = false

    var body: some View {
        let desk = app.recordings
        if let job = desk.current, job.meetingId == meeting.id {
            RecordingControls(desk: desk)
        } else if let job = desk.job(meeting: meeting.id), job.phase == .unfinished {
            JobButtons(job: job)
        } else if meeting.canLeave {
            Button { leave() } label: {
                HStack(spacing: 6) {
                    if leaving { ProgressView().controlSize(.mini) }
                    Text(meeting.state.isLive ? "Take the Bot Out" : "Cancel")
                }
            }
            .buttonStyle(.acornSecondary(small: true, tint: meeting.state.isLive ? AcornColor.rust : nil))
            .disabled(leaving)
            .accessibilityIdentifier("meeting.leave")
        } else if meeting.isRecordingNow, desk.job(meeting: meeting.id) == nil {
            // Another device records it, or did until it was lost.
            Button("End Without Sound…") { ends = true }.buttonStyle(.acornSecondary(small: true)).disabled(leaving)
                .accessibilityIdentifier("meeting.abandon")
                .confirmationDialog("End this recording here?", isPresented: $ends, titleVisibility: .visible) {
                    Button("End Without Sound", role: .destructive) { run { try await store.meetings.abandon(meeting.id) } }
                } message: {
                    Text("Another device records it. Do this only when that device does not come back. The words so far stay, and the sound can still arrive later.")
                }
        }
    }

    private func leave() { run { try await store.meetings.leave(meeting.id) } }

    private func run(_ work: @escaping () async throws -> Void) {
        leaving = true
        Task {
            do { try await work() } catch { store.report(error) }
            leaving = false
        }
    }
}

// MARK: - Coming up

/// A call from the calendar, with the choice to send a bot.
private struct UpcomingRow: View {
    var event: UpcomingMeeting
    @Environment(AcornStore.self) private var store
    @State private var narrow = false

    var body: some View {
        let layout = narrow ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8)) : AnyLayout(HStackLayout(spacing: 12))
        layout {
            VStack(alignment: .leading, spacing: 2) {
                Text(event.title.isEmpty ? String(localized: "Call") : event.title).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).roomyLines(1)
                Text(facts).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).roomyLines(1)
                if !event.canJoin, let why = event.why { Text(why).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).roomyLines(2) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            if event.canJoin { choice }
        }
        .groupRow(vertical: 10)
        .onGeometryChange(for: Bool.self) { $0.size.width < 430 } action: { narrow = $0 }
        .animation(Motion.quick, value: event)
    }

    @ViewBuilder private var choice: some View {
        HStack(spacing: 8) {
            if event.willJoin {
                MeetingBotMenu(title: String(localized: "Bot for this call"), botId: Binding(get: { event.botId }, set: { plan(.send, bot: $0) }))
                Text("joins").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize()
                Button("Skip") { plan(.skip) }.buttonStyle(.acornSecondary(small: true)).fixedSize()
                    .accessibilityLabel("Skip \(event.title)")
            } else {
                if event.plan == .skip, event.auto { Text("Skipped").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
                Button("Send Bot") { plan(.send) }.buttonStyle(.acornSecondary(small: true))
                    .accessibilityLabel("Send a bot to \(event.title)")
            }
        }
        // A long name of a bot gets shorter; the title and Skip stay.
        .frame(maxWidth: narrow ? .infinity : 260, alignment: narrow ? .leading : .trailing)
        .fixedSize(horizontal: !narrow && !event.willJoin, vertical: false)
    }

    private var facts: String {
        var parts = [UpcomingTime.words(event.start)]
        if !event.platform.title.isEmpty { parts.append(event.platform.title) }
        if !event.people.isEmpty { parts.append(event.people.count > 2 ? String(localized: "\(event.people.count) people") : event.people.formatted(.list(type: .and, width: .narrow))) }
        return parts.joined(separator: " · ")
    }

    private func plan(_ p: MeetingPlan, bot: String? = nil) { store.attempt { try await $0.meetings.plan(event, p, botId: bot) } }
}

/// A bot is sent to this link at a time.
private struct PlannedRow: View {
    var meeting: Meeting
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        HStack(spacing: 12) {
            Button { app.open(meeting: meeting.id) } label: {
                VStack(alignment: .leading, spacing: 2) {
                    Text(meeting.shownTitle).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).roomyLines(1)
                    Text([UpcomingTime.words(meeting.date), meeting.place, (store.bot(meeting.botId)?.name).map { String(localized: "\($0) joins") }].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).roomyLines(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.acornRow(inset: -6))
            LiveControls(meeting: meeting)
        }
        .groupRow(vertical: 10)
    }
}

/// "in 12 min", "Today 15:30", "Tomorrow 09:00", "Fri 14:00", "Wed, Jan 13 14:00".
enum UpcomingTime {
    static func words(_ d: Date, now: Date = Date()) -> String {
        let s = d.timeIntervalSince(now)
        let clock = d.formatted(date: .omitted, time: .shortened)
        if s <= 0 { return String(localized: "Since \(clock)") }
        if s < 3600 { return String(localized: "In \(max(1, Int((s / 60).rounded()))) min") }
        let c = Calendar.current
        if c.isDate(d, inSameDayAs: now) { return String(localized: "Today \(clock)") }
        if let t = c.date(byAdding: .day, value: 1, to: now), c.isDate(d, inSameDayAs: t) { return String(localized: "Tomorrow \(clock)") }
        if s < 6 * 86400 { return d.formatted(.dateTime.weekday(.abbreviated)) + " " + clock }
        // Further away a weekday alone would read as this week.
        let day = Date.FormatStyle.dateTime.weekday(.abbreviated).month(.abbreviated).day()
        return d.formatted(c.isDate(d, equalTo: now, toGranularity: .year) ? day : day.year()) + " " + clock
    }
}

// MARK: - Empty

/// The page before the first meeting: what it is for, and the ways to begin.
private struct FirstMeeting: View {
    var record: Bool
    var addFile: () -> Void
    @Environment(AppModel.self) private var app

    var body: some View {
        VStack(spacing: 18) {
            VStack(spacing: Space.s) {
                Image(systemName: "person.wave.2").font(.system(size: 28, weight: .light)).foregroundStyle(AcornColor.accent)
                    .frame(width: textScaled(64), height: textScaled(64)).background(AcornColor.accentSoft, in: Circle()).accessibilityHidden(true)
                Text("Acorn listens and writes it down").font(.acornDisplay(22)).foregroundStyle(AcornColor.ink).multilineTextAlignment(.center)
                Text("You get a summary, the open tasks, and every word with its moment in the sound. Your bots can read it too.")
                    .font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center).frame(maxWidth: 400)
            }
            .padding(.top, 12)
            VStack(spacing: 10) {
                SendBotBox()
                if record {
                    let mac = app.recordings.canRecord(.mac)
                    HintRow(symbol: "record.circle", title: mac ? String(localized: "Record a call on this Mac") : String(localized: "Record a talk"),
                            message: mac ? String(localized: "Works with every app, and no bot joins. A talk in the room works too.") : String(localized: "Put the phone on the table. Acorn hears who speaks."),
                            action: String(localized: "Record…"), tint: AcornColor.rust) { app.meetingSheet = .record }
                }
                HintRow(symbol: "waveform.badge.plus", title: String(localized: "Add a recording you have"), message: String(localized: "An audio file from another app or a dictaphone.") + (PlatformTouch.isTouch ? "" : " " + String(localized: "You can also drop it here.")), action: String(localized: "Choose a File…"), tint: AcornColor.sky, run: addFile)
                HintRow(symbol: "calendar.badge.plus", title: String(localized: "Show the calls of your calendar"), message: String(localized: "Then a bot can join them by itself, if you want that."), action: String(localized: "Add a Calendar"), tint: AcornColor.moss) {
                    app.openMeetingSettings(String(localized: "Calendars"))
                }
            }
        }
        .frame(maxWidth: 560).frame(maxWidth: .infinity)
    }
}

/// Over the page while an audio file is held over it.
private struct AudioDropHint: View {
    var body: some View {
        VStack(spacing: 8) {
            Image(systemName: "waveform.badge.plus").font(.system(size: 26, weight: .light))
            Text("Drop to write it down").font(.acornHeadline)
        }
        .foregroundStyle(AcornColor.accent)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .acornSurface(AcornColor.accentSoft, stroke: AcornColor.accent, lineWidth: 2, dash: [7, 5])
        .padding(14)
        .allowsHitTesting(false)
        .transition(.opacity)
    }
}
