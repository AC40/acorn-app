import Foundation
import Observation

/// The lines of one transcript, kept current by `meeting.segments`.
@MainActor
@Observable
public final class MeetingLines {
    public let meetingId: String
    /// In the order they were said.
    public private(set) var segments: [MeetingSegment] = []
    public private(set) var hasLoaded = false
    public private(set) var isLoading = false
    public private(set) var error: AcornError?
    /// Goes up with every change, cheaper to watch than the lines.
    public private(set) var version = 0
    @ObservationIgnored private(set) var rev = 0
    @ObservationIgnored private var catching = false
    @ObservationIgnored private let api: APIClient
    /// The server's words for this id changed since the last write to disk.
    @ObservationIgnored var isDirty = false

    init(meetingId: String, api: APIClient) {
        self.meetingId = meetingId
        self.api = api
    }

    struct Cache: Codable { var rev: Int; var segments: [MeetingSegment] }
    var cache: Cache { Cache(rev: rev, segments: segments) }
    func restore(_ c: Cache) {
        segments = c.segments
        rev = c.rev
        hasLoaded = true
        version += 1
    }

    /// Reads what is new, or all lines the first time.
    ///
    /// The read does not belong to the view that asks: a view that goes away
    /// while the page changes its layout would cancel it for the next view too.
    public func load() async {
        guard !isLoading else { catching = true; return }
        isLoading = true
        await Task { await read() }.value
    }

    private func read() async {
        defer { isLoading = false }
        repeat {
            catching = false
            do {
                let known = hasLoaded ? rev : nil
                let answer = try await api.meetingTranscript(meetingId, after: known)
                // A server that went back in time (a backup) counts from the start.
                if let known, answer.rev < known {
                    replace(try await api.meetingTranscript(meetingId))
                } else if known == nil {
                    replace(answer)
                } else {
                    merge(answer)
                }
                error = nil
            } catch {
                self.error = AcornError.from(error)
            }
        } while catching && error == nil
    }

    /// Reads all lines again.
    public func reload() async {
        hasLoaded = false
        await load()
    }

    func apply(_ e: MeetingSegments) {
        // Not open here. An answer that is under way may be older than this: ask once more.
        guard hasLoaded else { catching = isLoading; return }
        guard e.rev > rev else { return }
        if e.rev == rev + 1 { merge(e) } else { Task { await load() } }
    }

    private func replace(_ a: MeetingSegments) {
        segments = Self.sorted(a.segments)
        rev = a.rev
        hasLoaded = true
        changed()
    }

    func merge(_ a: MeetingSegments) {
        rev = max(rev, a.rev)
        guard !a.segments.isEmpty || !a.removed.isEmpty else { return }
        var list = segments
        if !a.removed.isEmpty {
            let gone = Set(a.removed)
            list.removeAll { gone.contains($0.id) }
        }
        for s in a.segments { Self.put(s, in: &list) }
        segments = list
        changed()
    }

    /// Shows a change at once; the server's answer replaces it.
    func set(_ s: MeetingSegment) {
        Self.put(s, in: &segments)
        changed()
    }

    func rename(from old: String, to new: String) {
        guard segments.contains(where: { $0.speakerId == old }) else { return }
        segments = segments.map { s in
            var s = s
            if s.speakerId == old { s.speakerId = new }
            return s
        }
        changed()
    }

    private func changed() {
        version += 1
        isDirty = true
    }

    /// New lines come at the end, so the search for the place starts there.
    private static func put(_ s: MeetingSegment, in list: inout [MeetingSegment]) {
        if let i = list.lastIndex(where: { $0.id == s.id }) {
            if list[i].startMs == s.startMs { list[i] = s; return }
            list.remove(at: i)
        }
        let at = list.lastIndex { $0.startMs <= s.startMs }.map { $0 + 1 } ?? 0
        list.insert(s, at: at)
    }

    private static func sorted(_ list: [MeetingSegment]) -> [MeetingSegment] {
        list.enumerated().sorted { ($0.element.startMs, $0.offset) < ($1.element.startMs, $1.offset) }.map(\.element)
    }

    /// The line that is spoken at a time: the last one that has begun.
    public static func index(at ms: Int, in list: [MeetingSegment]) -> Int? {
        var low = 0, high = list.count
        while low < high {
            let mid = (low + high) / 2
            if list[mid].startMs <= ms { low = mid + 1 } else { high = mid }
        }
        return low == 0 ? nil : low - 1
    }
}

/// The user's meetings: the list, open ones, what comes up, and the setup.
/// Belongs to an `AcornStore`, which passes the events on.
@MainActor
@Observable
public final class MeetingStore {
    @ObservationIgnored let api: APIClient
    /// Where meetings are kept for reading without a connection. Nil: nowhere.
    @ObservationIgnored let directory: URL?

    /// All meetings read so far, the newest first.
    public private(set) var meetings: [Meeting] = []
    public private(set) var hasLoaded = false
    public private(set) var isLoadingMore = false
    /// There are older ones on the server.
    public private(set) var hasMore = false
    /// False when the server is older than meetings.
    public private(set) var isSupported = true
    /// Why the list could not be read; it shows what it has.
    public private(set) var error: AcornError?
    /// Deleted since the app started (their cards say so).
    public private(set) var deleted: Set<String> = []

    public private(set) var upcoming: [UpcomingMeeting] = []
    public private(set) var sources: [MeetingCalendar] = []
    public private(set) var hasLoadedUpcoming = false
    public private(set) var isReadingCalendars = false
    /// When the calendar was read last, to read it again on screen.
    @ObservationIgnored private var upcomingAt = Date.distantPast
    /// Goes up when the server says the calendar changed.
    public private(set) var upcomingTick = 0

    public private(set) var setup: MeetingSetup?

    /// The notes in full, with the time they belong to.
    private var texts: [String: Text] = [:]
    struct Text: Codable, Hashable { var markdown: String; var updatedAt: Date? }
    @ObservationIgnored private var lines: [String: MeetingLines] = [:]

    init(api: APIClient, directory: URL?) {
        self.api = api
        self.directory = directory
        restore()
    }

    // MARK: Reading

    public func meeting(_ id: String?) -> Meeting? {
        guard let id else { return nil }
        return meetings.first { $0.id == id }
    }

    /// The call is going on, or a bot is on its way in, the oldest first.
    public var now: [Meeting] { meetings.filter(\.state.isNow).sorted { $0.date < $1.date } }
    /// Planned with a link and no calendar event (those are in `upcoming`).
    public var planned: [Meeting] { meetings.filter { $0.state == .scheduled }.sorted { $0.date < $1.date } }
    /// Ended, the newest first. The ones still being written down are among them.
    public var past: [Meeting] { meetings.filter { !$0.state.isNow && $0.state != .scheduled } }

    /// The notes in full; nil while they are not here.
    public func markdown(of id: String) -> String? { texts[id]?.markdown }

    /// The transcript of a meeting. It reads its lines when `load` is called.
    public func transcript(_ id: String) -> MeetingLines {
        if let l = lines[id] { return l }
        let l = MeetingLines(meetingId: id, api: api)
        if let c: MeetingLines.Cache = read(id + ".lines") { l.restore(c) }
        lines[id] = l
        return l
    }

    public func load() async {
        do {
            let page = try await api.meetings()
            isSupported = true
            // Older pages stay, but what the first page covers is as the server says.
            let ids = Set(page.meetings.map(\.id))
            let end = page.meetings.filter { !$0.state.isOpen }.map(\.date).min() ?? .distantFuture
            let older = page.more ? meetings.filter { !ids.contains($0.id) && !$0.state.isOpen && $0.date < end } : []
            meetings = Self.sorted(page.meetings.map(filled) + older)
            if older.isEmpty { hasMore = page.more }
            hasLoaded = true
            error = nil
            save()
        } catch {
            let e = AcornError.from(error)
            if e.status == 404 { isSupported = false; hasLoaded = true; return }
            if e.code != "cancelled" { self.error = e }
        }
    }

    public func loadMore() async {
        guard hasMore, !isLoadingMore, let last = meetings.last(where: { !$0.state.isOpen }) else { return }
        isLoadingMore = true
        defer { isLoadingMore = false }
        do {
            let page = try await api.meetings(state: "ended", before: last.startedAt ?? last.createdAt)
            let known = Set(meetings.map(\.id))
            let new = page.meetings.filter { !known.contains($0.id) }
            meetings = Self.sorted(meetings + new)
            // An answer with nothing new must not be asked for again and again.
            hasMore = page.more && !new.isEmpty
        } catch {
            let e = AcornError.from(error)
            if e.code != "cancelled" { self.error = e }
        }
    }

    /// Reads one meeting with its notes.
    @discardableResult
    public func open(_ id: String) async throws -> Meeting {
        do {
            let m = try await api.meeting(id)
            adopt(m)
            return m
        } catch {
            let e = AcornError.from(error)
            if e.status == 404 { drop(id) }
            throw e
        }
    }

    public func search(_ text: String, botId: String? = nil) async throws -> [MeetingHit] {
        do { return try await api.searchMeetings(text, botId: botId).hits } catch { throw AcornError.from(error) }
    }

    // MARK: Events

    func apply(_ event: ServerEvent) {
        switch event {
        case .meetingUpdated(let m):
            // Events come in order: one after the end means it was restored.
            deleted.remove(m.id)
            upsert(m)
        case .meetingSegments(let e): if let id = e.meetingId { lines[id]?.apply(e) }
        case .meetingDeleted(let id): drop(id)
        case .meetingSetup(let s): setup = s; save()
        case .meetingsUpcoming:
            upcomingAt = .distantPast
            upcomingTick += 1
        default: break
        }
    }

    /// After a reconnect: the list again, and what is open catches up.
    func resync() async {
        guard hasLoaded || !lines.isEmpty else { return }
        await load()
        if setup != nil { await loadSetup() }
        upcomingAt = .distantPast
        upcomingTick += 1
        for l in lines.values where l.hasLoaded { await l.load() }
        for id in texts.keys { if let m = meeting(id), isStale(m) { _ = try? await open(id) } }
    }

    func forgetForRestore() {
        meetings = []
        texts = [:]
        lines = [:]
        deleted = []
        upcoming = []
        setup = nil
        hasLoaded = false
        hasLoadedUpcoming = false
        if let directory { try? FileManager.default.removeItem(at: directory) }
        Task { await load() }
    }

    /// The notes here are older than what the list says there are.
    public func isStale(_ m: Meeting) -> Bool {
        guard let t = texts[m.id] else { return true }
        return t.updatedAt != m.notes.updatedAt
    }

    /// Takes a meeting as `GET /api/meetings/{id}` gives it: with its notes.
    func adopt(_ m: Meeting) {
        texts[m.id] = Text(markdown: m.notes.markdown, updatedAt: m.notes.updatedAt)
        deleted.remove(m.id)
        put(m)
        write(m, id: m.id)
        save()
    }

    /// Takes a meeting as lists and events carry it. An answer that comes after the meeting was deleted does not bring it back.
    func upsert(_ m: Meeting) {
        guard !deleted.contains(m.id) else { return }
        // An older answer that was on its way while a newer event came in.
        if let old = meeting(m.id), m.updatedAt.timeIntervalSince(old.updatedAt) < -0.002 { return }
        if !m.notes.markdown.isEmpty { texts[m.id] = Text(markdown: m.notes.markdown, updatedAt: m.notes.updatedAt) }
        put(filled(m))
        if !m.state.isNow { save() }
    }

    private func put(_ m: Meeting) {
        if let i = meetings.firstIndex(where: { $0.id == m.id }) {
            let moved = meetings[i].date != m.date
            meetings[i] = m
            if moved { meetings = Self.sorted(meetings) }
        } else {
            meetings = Self.sorted(meetings + [m])
        }
    }

    private func filled(_ m: Meeting) -> Meeting {
        var m = m
        if m.notes.markdown.isEmpty, let t = texts[m.id] { m.notes.markdown = t.markdown }
        return m
    }

    private func drop(_ id: String) {
        meetings.removeAll { $0.id == id }
        texts[id] = nil
        lines[id] = nil
        deleted.insert(id)
        for i in upcoming.indices where upcoming[i].meetingId == id { upcoming[i].meetingId = nil }
        remove(id)
        save()
    }

    private static func sorted(_ list: [Meeting]) -> [Meeting] { list.sorted { ($0.date, $0.id) > ($1.date, $1.id) } }

    // MARK: Changes

    /// Shows a change at once and takes it back when the server refuses it.
    private func change(_ id: String, _ edit: (inout Meeting) -> Void, _ send: () async throws -> Meeting) async throws {
        let before = meeting(id)
        if var m = before { edit(&m); put(m); if texts[id] != nil { texts[id]?.markdown = m.notes.markdown } }
        do { adoptAnswer(try await send()) } catch {
            if let before { put(before); if texts[id] != nil { texts[id]?.markdown = before.notes.markdown } }
            throw AcornError.from(error)
        }
    }

    /// The answer to a change holds the notes in full; one without them
    /// (an empty text where there was one) keeps what is here.
    private func adoptAnswer(_ m: Meeting) {
        if m.notes.markdown.isEmpty, let t = texts[m.id], !t.markdown.isEmpty, m.notes.updatedAt == t.updatedAt { upsert(m) } else { adopt(m) }
    }

    /// Sends a bot to a call.
    @discardableResult
    public func join(_ body: MeetingJoinRequest) async throws -> Meeting {
        do {
            let m = try await api.joinMeeting(body)
            deleted.remove(m.id)
            upsert(m)
            return meeting(m.id) ?? m
        } catch { throw AcornError.from(error) }
    }

    @discardableResult
    public func newRecording(_ body: NewRecording) async throws -> Meeting {
        do {
            let m = try await api.newRecording(body)
            upsert(m)
            return meeting(m.id) ?? m
        } catch { throw AcornError.from(error) }
    }

    public func rename(_ id: String, title: String) async throws {
        try await change(id, { $0.title = title }) { try await api.updateMeeting(id, MeetingPatch(title: title)) }
    }
    public func setBot(_ id: String, botId: String) async throws {
        try await change(id, { $0.botId = botId }) { try await api.updateMeeting(id, MeetingPatch(botId: botId)) }
    }
    public func saveNotes(_ id: String, markdown: String) async throws {
        try await change(id, { $0.notes.markdown = markdown; $0.notes.edited = true }) {
            try await api.updateMeeting(id, MeetingPatch(notes: .init(markdown: markdown)))
        }
    }
    public func saveSummary(_ id: String, _ summary: String) async throws {
        try await change(id, { $0.notes.summary = summary; $0.notes.edited = true }) {
            try await api.updateMeeting(id, MeetingPatch(notes: .init(summary: summary)))
        }
    }
    public func leave(_ id: String) async throws { try await change(id, { _ in }) { try await api.leaveMeeting(id) } }
    public func abandon(_ id: String) async throws { try await change(id, { _ in }) { try await api.abandonMeeting(id) } }
    public func retry(_ id: String) async throws { try await change(id, { _ in }) { try await api.retryMeeting(id) } }
    public func transcribe(_ id: String) async throws {
        try await change(id, { $0.transcript.state = .working; $0.transcript.problem = nil }) { try await api.transcribeMeeting(id) }
    }
    public func writeNotes(_ id: String, instructions: String? = nil, botId: String? = nil) async throws {
        try await change(id, { $0.notes.state = .writing; $0.notes.problem = nil }) {
            try await api.writeMeetingNotes(id, instructions: instructions, botId: botId)
        }
    }

    public func setSpeaker(_ id: String, _ speaker: String, name: String) async throws {
        try await change(id, { m in
            if let i = m.speakers.firstIndex(where: { $0.id == speaker }) { m.speakers[i].name = name }
        }) { try await api.updateSpeaker(id, speaker: speaker, MeetingSpeakerPatch(name: name)) }
    }
    public func setMe(_ id: String, _ speaker: String, _ isMe: Bool) async throws {
        try await change(id, { m in
            for i in m.speakers.indices { m.speakers[i].isMe = m.speakers[i].id == speaker ? isMe : (isMe ? false : m.speakers[i].isMe) }
        }) { try await api.updateSpeaker(id, speaker: speaker, MeetingSpeakerPatch(isMe: isMe)) }
    }
    /// Two speakers are the same person: the lines of the first go to the second.
    public func merge(_ id: String, _ speaker: String, into other: String) async throws {
        try await change(id, { m in m.speakers.removeAll { $0.id == speaker } }) {
            try await api.updateSpeaker(id, speaker: speaker, MeetingSpeakerPatch(mergeInto: other))
        }
        lines[id]?.rename(from: speaker, to: other)
        await lines[id]?.load()
    }

    public func setAction(_ id: String, _ action: String, _ patch: MeetingActionPatch) async throws {
        try await change(id, { m in
            guard let i = m.notes.actions.firstIndex(where: { $0.id == action }) else { return }
            if let done = patch.done { m.notes.actions[i].done = done }
            if let text = patch.text { m.notes.actions[i].text = text }
            if let owner = patch.owner { m.notes.actions[i].owner = owner }
            if let due = patch.due { m.notes.actions[i].due = due }
        }) { try await api.updateMeetingAction(id, action: action, patch) }
    }
    public func addAction(_ id: String, _ text: String) async throws {
        try await change(id, { _ in }) { try await api.addMeetingAction(id, text: text) }
    }
    public func deleteAction(_ id: String, _ action: String) async throws {
        let before = meeting(id)
        if var m = before { m.notes.actions.removeAll { $0.id == action }; put(m) }
        do { try await api.deleteMeetingAction(id, action: action) } catch {
            if let before { put(before) }
            throw AcornError.from(error)
        }
    }
    public func give(_ id: String, _ action: String, to botId: String) async throws {
        try await change(id, { _ in }) { try await api.giveMeetingAction(id, action: action, botId: botId) }
    }

    public func correct(_ id: String, _ segment: MeetingSegment, text: String? = nil, speakerId: String? = nil) async throws {
        let l = transcript(id)
        var new = segment
        if let text { new.text = text; new.edited = true }
        if let speakerId { new.speakerId = speakerId }
        l.set(new)
        do { l.set(try await api.updateSegment(id, segment: segment.id, text: text, speakerId: speakerId)) } catch {
            l.set(segment)
            throw AcornError.from(error)
        }
    }

    public func pause(_ id: String) async throws { do { try await api.pauseMeeting(id) } catch { throw AcornError.from(error) } }
    public func resume(_ id: String) async throws { do { try await api.resumeMeeting(id) } catch { throw AcornError.from(error) } }

    public func delete(_ id: String) async throws {
        do { try await api.deleteMeeting(id) } catch { throw AcornError.from(error) }
        drop(id)
    }

    /// It came back from the deleted things.
    func returned(_ id: String) async {
        deleted.remove(id)
        if (try? await open(id)) == nil { await load() }
    }

    // MARK: Coming up

    public func loadUpcoming(refresh: Bool = false) async {
        guard refresh || Date().timeIntervalSince(upcomingAt) > 60 || !hasLoadedUpcoming else { return }
        isReadingCalendars = refresh
        defer { isReadingCalendars = false }
        do {
            let u = try await api.upcomingMeetings(refresh: refresh)
            upcoming = u.events.sorted { ($0.start, $0.id) < ($1.start, $1.id) }
            sources = u.sources
            hasLoadedUpcoming = true
            upcomingAt = Date()
            save()
        } catch {
            if AcornError.from(error).status == 404 { hasLoadedUpcoming = true }
        }
    }

    public func plan(_ event: UpcomingMeeting, _ plan: MeetingPlan, botId: String? = nil) async throws {
        func set(_ e: UpcomingMeeting) { if let i = upcoming.firstIndex(where: { $0.id == e.id }) { upcoming[i] = e } }
        var new = event
        new.plan = plan
        if let botId { new.botId = botId }
        set(new)
        do { set(try await api.planMeeting(event.id, plan, botId: botId)) } catch {
            set(event)
            throw AcornError.from(error)
        }
    }

    // MARK: Setup

    #if DEBUG
    /// Pictures and tests.
    public func show(setup s: MeetingSetup) { setup = s }
    #endif

    public func loadSetup() async {
        if let s = try? await api.meetingSetup() { setup = s; save() }
    }

    /// Shows the change at once; the answer holds the whole setup.
    public func update(_ patch: MeetingSettingsPatch) async throws {
        let before = setup
        if let s = setup { setup?.settings = patch.applied(to: s.settings) }
        try await setting(orBack: before) { try await api.updateMeetingSettings(patch) }
    }

    private func setting(orBack before: MeetingSetup?, _ send: () async throws -> MeetingSetup) async throws {
        do {
            setup = try await send()
            save()
        } catch {
            setup = before
            throw AcornError.from(error)
        }
    }

    public func installJoiner() async throws { try await setting(orBack: setup) { try await api.installJoiner() } }
    public func connectJoiner(url: String, apiKey: String) async throws { try await setting(orBack: setup) { try await api.connectJoiner(url: url, apiKey: apiKey) } }
    public func setZoomKeys(clientId: String, clientSecret: String) async throws {
        try await setting(orBack: setup) { try await api.setZoomKeys(clientId: clientId, clientSecret: clientSecret) }
    }
    public func removeJoiner() async throws {
        do { try await api.removeJoiner() } catch { throw AcornError.from(error) }
        await loadSetup()
    }
    public func connectCal(apiKey: String, url: String?) async throws { try await setting(orBack: setup) { try await api.connectCal(apiKey: apiKey, url: url) } }
    public func disconnectCal() async throws {
        do { try await api.disconnectCal() } catch { throw AcornError.from(error) }
        await loadSetup()
    }
    public func addFeed(url: String, name: String?) async throws {
        try await setting(orBack: setup) { try await api.addCalendarFeed(url: url, name: name) }
        await loadUpcoming(refresh: true)
    }
    public func removeFeed(_ id: String) async throws {
        do { try await api.removeCalendarFeed(id) } catch { throw AcornError.from(error) }
        setup?.feeds.removeAll { $0.id == id }
        await loadUpcoming(refresh: true)
    }

    // MARK: On disk

    private struct Kept: Codable {
        var meetings: [Meeting]
        var upcoming: UpcomingMeetings
        var setup: MeetingSetup?
        var more: Bool
    }

    @ObservationIgnored private var saving: Task<Void, Never>?

    /// Writes the list a moment later; many changes make one write.
    private func save() {
        guard directory != nil, saving == nil else { return }
        saving = Task { [weak self] in
            try? await Task.sleep(for: .seconds(1))
            self?.saveNow()
        }
    }

    /// Writes the list and open transcripts now (the app goes to the background).
    public func saveNow() {
        saving?.cancel()
        saving = nil
        guard directory != nil else { return }
        let kept = meetings.prefix(60).map { m in
            var m = m
            m.notes.markdown = ""
            return m
        }
        write(Kept(meetings: kept, upcoming: UpcomingMeetings(events: upcoming, sources: sources), setup: setup, more: hasMore || meetings.count > 60), id: "list")
        for (id, l) in lines where l.hasLoaded && l.isDirty {
            l.isDirty = false
            write(l.cache, id: id + ".lines")
        }
    }

    private func restore() {
        guard let k: Kept = read("list") else { return }
        meetings = Self.sorted(k.meetings)
        upcoming = k.upcoming.events
        sources = k.upcoming.sources
        setup = k.setup
        hasMore = k.more
        hasLoaded = true
        hasLoadedUpcoming = true
    }

    /// Notes that were read before, for reading without a connection.
    public func restoreText(_ id: String) {
        guard texts[id] == nil, let m: Meeting = read(id) else { return }
        texts[id] = Text(markdown: m.notes.markdown, updatedAt: m.notes.updatedAt)
        if let now = meeting(id) { put(filled(now)) } else { put(m) }
    }

    private func file(_ id: String) -> URL? {
        directory?.appendingPathComponent(id.replacingOccurrences(of: "/", with: "_") + ".json")
    }

    private func write(_ value: some Encodable, id: String) {
        guard let directory, let url = file(id), let data = try? AcornJSON.encoder.encode(value) else { return }
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? data.write(to: url, options: .atomic)
    }

    private func read<T: Decodable>(_ id: String) -> T? {
        guard let url = file(id), let data = try? Data(contentsOf: url) else { return nil }
        return try? AcornJSON.decoder.decode(T.self, from: data)
    }

    private func remove(_ id: String) {
        for name in [id, id + ".lines"] { if let url = file(name) { try? FileManager.default.removeItem(at: url) } }
    }
}
