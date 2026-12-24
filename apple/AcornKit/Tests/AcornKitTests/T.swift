import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Decoding")
struct DecodingTests {
    @Test func everyFixtureDecodes() throws {
        func check<T: Decodable>(_ t: T.Type, _ name: String) throws {
            do { _ = try AcornJSON.decoder.decode(T.self, from: Fixtures.data(name)) } catch {
                Issue.record("\(name).json → \(T.self): \(error)")
            }
        }
        try check([Bot].self, "bots")
        try check([ApprovalRequest].self, "approvals")
        try check([AcornNotification].self, "notifications")
        try check([Routine].self, "routines")
        try check([RoutineRun].self, "routine-runs")
        try check([AgentInfo].self, "agents")
        try check([ProviderInfo].self, "providers")
        try check(BrainCatalog.self, "brains")
        try check([BotTemplate].self, "templates")
        try check([Connection].self, "connections")
        try check([ConnectionTemplate].self, "catalog")
        try check([Secret].self, "secrets")
        try check([ApprovalRule].self, "rules")
        try check([Device].self, "devices")
        try check([Memory].self, "memories")
        try check([FileEntry].self, "files")
        try check(ServerInfo.self, "info")
        try check(LoginFlow.self, "login-flow")
        for t in ["thr_pip", "thr_scout", "thr_fern", "thr_mabel"] { try check(ItemPage.self, "items-\(t)") }
    }

    @Test func itemPayloads() {
        let items = Fixtures.items("thr_pip")
        func kind(_ seq: Int) -> ItemPayload? { items.first { $0.seq == seq }?.payload }
        if case .toolCall(let d) = kind(7) { #expect(d.kind == .execute) } else { Issue.record("seq 7 should be a tool call") }
        if case .handoff(let d) = kind(11) { #expect(d.mode == .summary) } else { Issue.record("seq 11 should be a handoff") }
        if case .plan(let d) = kind(20) { #expect(d.entries.count == 3) } else { Issue.record("seq 20 should be a plan") }
        if case .botMessage(let d) = kind(16) { #expect(d.direction == .in) } else { Issue.record("seq 16 should be a bot message") }
    }

    @Test func unknownValuesDoNotFail() throws {
        let json = #"""
        {"id":"i","threadId":"t","seq":1,"turnId":null,"kind":"hologram","author":{"type":"alien"},
         "createdAt":"2026-12-17T09:41:00.123456789Z","updatedAt":"2026-12-17T09:41:00Z","status":"teleporting","text":"hi","data":{}}
        """#
        let item = try AcornJSON.decoder.decode(Item.self, from: Data(json.utf8))
        #expect(item.text == "hi")
    }

    struct Canned: HTTPTransport {
        var status: Int
        var body: String
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
        }
    }

    @Test func errorEnvelopeKeepsMessageAndHint() async {
        let json = #"{"error":{"code":"invalid_code","message":"That pairing code isn't valid.","hint":"Run acorn pair."}}"#
        let api = APIClient(baseURL: Fixtures.serverURL, token: nil, transport: Canned(status: 400, body: json))
        do {
            _ = try await api.info()
            Issue.record("expected an error")
        } catch let error as AcornError {
            #expect(error.code == "invalid_code")
            #expect(error.message == "That pairing code isn't valid.")
            #expect(error.hint == "Run acorn pair.")
        } catch { Issue.record("wrong error type \(error)") }
    }

    @Test func plainStatusGetsHumanMessage() async {
        let api = APIClient(baseURL: Fixtures.serverURL, token: "t", transport: Canned(status: 401, body: "nope"))
        do { _ = try await api.bots() } catch let error as AcornError {
            #expect(error.isUnauthorized)
            #expect(error.hint != nil)
        } catch { Issue.record("wrong error type") }
    }

    @Test func helloAndResyncDecode() throws {
        let hello = try AcornJSON.decoder.decode(HelloEvent.self, from: Data(#"{"deviceId":"dev_1","serverTime":"2026-12-17T09:41:00Z","eventSeq":42,"bootId":"b1"}"#.utf8))
        #expect(hello.eventSeq == 42 && hello.bootId == "b1")
        let resync = try AcornJSON.decoder.decode(ResyncEvent.self, from: Data(#"{"eventSeq":43}"#.utf8))
        #expect(resync.eventSeq == 43)
    }

    @Test func eventsDecode() throws {
        let hello = #"{"type":"hello","data":{"deviceId":"d","serverTime":"2026-12-17T09:41:00Z","eventSeq":42}}"#
        let env = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(hello.utf8))
        if case .hello(let h) = env.event { #expect(h.eventSeq == 42) } else { Issue.record("expected hello") }
        let delta = #"{"type":"item.delta","seq":7,"data":{"itemId":"i","threadId":"t","seq":3,"textDelta":"Hel"}}"#
        let d = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(delta.utf8))
        #expect(d.seq == 7)
        if case .itemDelta(let x) = d.event { #expect(x.textDelta == "Hel") } else { Issue.record("expected delta") }
        let run = #"{"type":"routine.run","seq":8,"data":{"id":"run_1","routineId":"rtn_1","startedAt":"2026-12-17T09:41:00Z","status":"skipped","trigger":"webhook","reason":"Busy.","itemSeq":12}}"#
        if case .routineRun(let r) = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(run.utf8)).event {
            #expect(r.status == .skipped && r.trigger == .webhook && r.itemSeq == 12 && r.reason == "Busy.")
        } else { Issue.record("expected routine.run") }
        let gone = #"{"type":"routine.deleted","data":{"id":"rtn_1"}}"#
        if case .routineDeleted(let id) = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(gone.utf8)).event {
            #expect(id == "rtn_1")
        } else { Issue.record("expected routine.deleted") }
        let odd = #"{"type":"future.thing","data":{"x":1}}"#
        _ = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(odd.utf8))
    }
}

@Suite("Encoding")
struct EncodingTests {
    @Test func botPatchSendsNullForAllSecrets() throws {
        var patch = BotPatch()
        patch.secretIds = .some(nil)
        let json = String(decoding: try AcornJSON.encoder.encode(patch), as: UTF8.self)
        #expect(json.contains(#""secretIds":null"#))
        let empty = String(decoding: try AcornJSON.encoder.encode(BotPatch()), as: UTF8.self)
        #expect(!empty.contains("secretIds"))
    }

    @Test func approvalDecisionsUseProtocolShape() throws {
        func json(_ r: ApprovalDecisionRequest) throws -> [String: String] {
            try JSONDecoder().decode([String: String].self, from: AcornJSON.encoder.encode(r))
        }
        #expect(try json(.init(.allowAlways)) == ["decision": "allow_always"])
        #expect(try json(.init(.answer, optionId: "opt_b")) == ["decision": "opt_b"])
        #expect(try json(.init(.answer, answer: "Tuesday")) == ["decision": "allow_once", "note": "Tuesday"])
        #expect(try json(.init(.deny)) == ["decision": "deny"])
    }
}

@Suite("Connection catalog")
struct CatalogTests {
    @Test func protocolShapeMatchesExistingConnections() throws {
        let catalog = Fixtures.decode([ConnectionTemplate].self, "catalog")
        let connections = Fixtures.decode([Connection].self, "connections")
        let github = try #require(catalog.first { $0.id == "github" })
        #expect(github.secrets == ["GITHUB_TOKEN"])
        #expect(github.auth == .header)
        #expect(connections.contains { github.matches($0) })
        let playwright = try #require(catalog.first { $0.id == "playwright" })
        #expect(playwright.transport == .stdio)
        #expect(!connections.contains { playwright.matches($0) })
    }

    @Test func flatShapeWithNeedsDecodes() throws {
        let json = #"""
        {"id":"filesystem","name":"Files on the server","description":"One folder.","transport":"stdio","command":"npx",
         "args":["-y","@modelcontextprotocol/server-filesystem","{{input:folder}}"],"auth":"none",
         "needs":[{"kind":"input","id":"folder","label":"Folder","description":"Full path."},
                  {"kind":"secret","id":"FS_TOKEN","label":"Token","description":""}],
         "docsUrl":"https://example.com","verified":"2026-12-17"}
        """#
        let t = try AcornJSON.decoder.decode(ConnectionTemplate.self, from: Data(json.utf8))
        #expect(t.transport == .stdio)
        #expect(t.secrets == ["FS_TOKEN"])
        #expect(t.inputNeeds.map(\.id) == ["folder"])
        #expect(t.filledInput(["folder": "/srv/shared"]).args?.last == "/srv/shared")
        #expect(t.input.name == "Files on the server")
    }

    @Test func inputPlaceholdersWithoutNeeds() throws {
        // What the wired server sends today: the gateway template converted to the protocol shape, without `needs`.
        let json = #"{"id":"filesystem","name":"Files","description":"","icon":null,"auth":"none","secrets":[],"input":{"name":"Files","transport":"stdio","command":"npx","args":["-y","pkg","{{input:folder}}"],"botIds":null}}"#
        let t = try AcornJSON.decoder.decode(ConnectionTemplate.self, from: Data(json.utf8))
        #expect(t.inputNeeds.map(\.id) == ["folder"])
        #expect(t.inputNeeds.first?.label == "Folder")
    }
}

@Suite("Schedules")
struct ScheduleTests {
    @Test func humanText() {
        #expect(ScheduleText.describe(.cron("0 8 * * 1-5")).hasPrefix("Weekdays at "))
        #expect(ScheduleText.describe(.cron("0 8 * * 1-5")).contains("8:00"))
        #expect(ScheduleText.describe(.cron("0 2 * * *")).hasPrefix("Every day at "))
        #expect(ScheduleText.describe(.every(seconds: 14400)) == "Every 4 hours")
    }

    @Test func draftRoundTrip() {
        let drafts: [ScheduleDraft] = [.weekly(days: [1, 3, 5], hour: 9, minute: 30), .dailyAt(hour: 7, minute: 5), .everyHours(4)]
        for draft in drafts {
            #expect(ScheduleDraft(draft.schedule()) == draft)
        }
        #expect(ScheduleDraft.weekly(days: [1, 2, 3, 4, 5], hour: 8, minute: 0).humanText.hasPrefix("Weekdays at "))
    }
}

@Suite("Triggers")
struct TriggerTests {
    @Test func routinesListTriggersInWords() throws {
        let routines = try AcornJSON.decoder.decode([Routine].self, from: Fixtures.data("routines"))
        let morning = try #require(routines.first { $0.id == "rtn_morning" })
        #expect(morning.triggers.map(\.type) == [.schedule, .webhook])
        #expect(morning.scheduleText.hasSuffix(" · Webhook"))
        #expect(morning.running)
        let health = try #require(routines.first { $0.id == "rtn_health" })
        let watch = try #require(health.triggers.last)
        #expect(watch.text == "When status.example.com changes")
        #expect(watch.paused && watch.state?.failures == 5 && watch.pausedReason != nil)
        #expect(watch.watch?.source.selector == "#incidents")
    }

    @Test func oldRoutineWithoutTriggersStillReads() throws {
        let json = #"{"id":"r","botId":"b","name":"n","prompt":"p","schedule":{"type":"interval","everySeconds":14400},"enabled":true,"humanSchedule":"Every 4 hours"}"#
        let r = try AcornJSON.decoder.decode(Routine.self, from: Data(json.utf8))
        #expect(r.triggers.isEmpty && !r.running)
        #expect(r.scheduleText == "Every 4 hours")
    }

    @Test func inputSendsTriggersAndKeepsIds() throws {
        var hook = RoutineTrigger.webhook
        hook.id = "trg_1"
        let input = RoutineInput(botId: "b", name: "n", prompt: "p", triggers: [
            RoutineTrigger(schedule: .every(seconds: 3600)), hook,
            RoutineTrigger(watch: WatchConfig(source: WatchSource(kind: .command, command: "ls"), everySeconds: 300)),
        ])
        let obj = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(input)) as! [String: Any]
        #expect(obj["schedule"] == nil)
        let list = try #require(obj["triggers"] as? [[String: Any]])
        #expect(list.map { $0["type"] as? String } == ["schedule", "webhook", "watch"])
        #expect(list[1]["id"] as? String == "trg_1")
        let watch = try #require(list[2]["watch"] as? [String: Any])
        #expect(watch["everySeconds"] as? Int == 300)
        #expect((watch["source"] as? [String: Any])?["command"] as? String == "ls")
        // The old one-schedule form still builds one schedule trigger.
        let old = RoutineInput(botId: "b", name: "n", prompt: "p", schedule: .every(seconds: 3600))
        #expect(old.triggers?.count == 1 && old.triggers?.first?.type == .schedule)
    }

    @Test func webhookURLGetsServerInFront() {
        let info = try! AcornJSON.decoder.decode(WebhookInfo.self, from: Data(#"{"url":"/hooks/routines/trg_1","keyHint":"••••abcd"}"#.utf8))
        #expect(info.fullURL(server: URL(string: "http://host:7777/")) == "http://host:7777/hooks/routines/trg_1")
        let abs = try! AcornJSON.decoder.decode(WebhookInfo.self, from: Data(#"{"url":"https://a.example/hooks/routines/t"}"#.utf8))
        #expect(abs.fullURL(server: URL(string: "http://host:7777")) == "https://a.example/hooks/routines/t")
    }
}

@Suite("Links")
struct LinkTests {
    @Test func pairLink() {
        let url = DeepLink.pair(server: URL(string: "http://home-server:7777")!, code: "123456").url
        guard case .pair(let server, let code) = DeepLink(url: url) else { Issue.record("not a pair link"); return }
        #expect(server.host() == "home-server")
        #expect(code == "123456")
    }

    @Test func addressNormalize() {
        #expect(ServerAddress.normalize("home-server")?.absoluteString == "http://home-server:7777")
        #expect(ServerAddress.normalize("https://acorn.example.com")?.absoluteString == "https://acorn.example.com")
        #expect(ServerAddress.normalize("  ") == nil)
    }

    @Test func backoffGrowsAndCaps() {
        let backoff = Backoff()
        #expect(backoff.delay(attempt: 0, random: 0.5) == 0.5)
        #expect(backoff.delay(attempt: 3, random: 0.5) == 4)
        #expect(backoff.delay(attempt: 30, random: 1) == 30)
        #expect(backoff.delay(attempt: 0, random: 0) == 0.4)
    }
}

@Suite("Thread store")
@MainActor
struct ThreadStoreTests {
    @Test func loadsAndAppliesDeltas() async {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: ["scout"])
        let bot = store.bot("scout")!
        let thread = store.thread(for: bot)
        #expect(thread.items.count == 6)  // includes the queued message
        #expect(thread.queued.count == 1)
        let streaming = thread.items.last!
        store.apply(.itemDelta(ItemDelta(itemId: streaming.id, threadId: bot.threadId, seq: streaming.seq, textDelta: " and more")))
        #expect(thread.items.last?.text?.hasSuffix(" and more") == true)
    }
}

/// The server's answer to a new message: queued until its turn starts.
nonisolated struct QueuedEchoTransport: HTTPTransport {
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        guard request.httpMethod == "POST", url.path.hasSuffix("/messages"), let body = request.httpBody,
              let sent = try JSONSerialization.jsonObject(with: body) as? [String: Any] else {
            return try await FixtureTransport().send(request)
        }
        let thread = url.pathComponents[3]
        let item: [String: Any] = ["id": "srv-1", "threadId": thread, "seq": 9999, "kind": "user_message",
                                   "author": ["type": "user"], "createdAt": "2026-12-18T12:00:00Z", "updatedAt": "2026-12-18T12:00:00Z",
                                   "status": "queued", "text": sent["text"] ?? "",
                                   "data": ["attachments": [], "voice": false, "clientId": sent["clientId"] ?? ""]]
        return (try JSONSerialization.data(withJSONObject: item),
                HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
    }
}

@Suite("Sending")
@MainActor
struct SendingTests {
    /// A message to a free bot stays one row in the thread from the tap to
    /// its turn: it never visits the queue (that made the thread jump).
    @Test func messageToAFreeBotNeverShowsAsQueued() async throws {
        let store = AcornStore(account: Fixtures.account, transport: QueuedEchoTransport())
        await store.refreshAll()
        let bot = try #require(store.bots.first { !$0.status.state.isBusy })
        let thread = store.thread(for: bot)
        await thread.loadInitial()
        let queuedBefore = thread.queued.count
        let item = try await thread.send(text: "hello", clientId: "c-1")
        #expect(item?.id == "srv-1")
        #expect(thread.queued.count == queuedBefore)
        #expect(thread.items.filter { $0.clientId == "c-1" }.count == 1)
        // The live event of the same item, still queued, changes nothing.
        var echoed = try #require(item)
        echoed.status = .queued
        store.apply(.itemCreated(echoed))
        #expect(thread.queued.count == queuedBefore)
        #expect(thread.items.filter { $0.clientId == "c-1" }.count == 1)
    }
}

@Suite("Pasted connections")
struct ConnectionPasteTests {
    @Test func webAddress() {
        let c = ConnectionPaste.parse("  https://mcp.executor.sh/mcp?connection=abc \n")
        #expect(c?.transport == .http)
        #expect(c?.url == "https://mcp.executor.sh/mcp?connection=abc")
        #expect(c?.name == "Executor")
        #expect(ConnectionPaste.parse("https://mcp.linear.app/mcp")?.name == "Linear")
        #expect(ConnectionPaste.parse("https://api.example.co.uk/mcp")?.name == "Example")
        #expect(ConnectionPaste.parse("http://127.0.0.1:8080/mcp")?.name == "Local server")
    }

    @Test func commandLine() {
        let c = ConnectionPaste.parse("BRAVE_API_KEY=abc npx -y @brave/brave-search-mcp-server --flag \"two words\"")
        #expect(c?.transport == .stdio)
        #expect(c?.command == "npx")
        #expect(c?.args == ["-y", "@brave/brave-search-mcp-server", "--flag", "two words"])
        #expect(c?.env == [NameValue(name: "BRAVE_API_KEY", value: "abc")])
        #expect(c?.name == "Brave Search")
        #expect(ConnectionPaste.parse("npx -y @playwright/mcp@latest --headless")?.name == "Playwright")
        #expect(ConnectionPaste.parse("uvx mcp-server-fetch")?.name == "Fetch")
        #expect(ConnectionPaste.parse("docker run -i --rm ghcr.io/acme/tools-mcp:1")?.command == "docker")
    }

    @Test func mcpAddCommands() {
        let http = ConnectionPaste.parse("claude mcp add --transport http executor https://mcp.executor.sh/mcp --header \"X-Key: secret value\"")
        #expect(http?.transport == .http)
        #expect(http?.name == "Executor")
        #expect(http?.url == "https://mcp.executor.sh/mcp")
        #expect(http?.headers == [NameValue(name: "X-Key", value: "secret value")])
        let stdio = ConnectionPaste.parse("claude mcp add airtable --env AIRTABLE_API_KEY=k -- npx -y airtable-mcp-server")
        #expect(stdio?.name == "Airtable")
        #expect(stdio?.command == "npx")
        #expect(stdio?.args == ["-y", "airtable-mcp-server"])
        #expect(stdio?.env == [NameValue(name: "AIRTABLE_API_KEY", value: "k")])
    }

    @Test func jsonConfigs() {
        let claude = ConnectionPaste.parse(#"{"mcpServers": {"github": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-github"], "env": {"GITHUB_TOKEN": "t"}}}}"#)
        #expect(claude?.name == "Github")
        #expect(claude?.command == "npx")
        #expect(claude?.args == ["-y", "@modelcontextprotocol/server-github"])
        #expect(claude?.env == [NameValue(name: "GITHUB_TOKEN", value: "t")])
        let vscode = ConnectionPaste.parse(#"{"servers": {"notion": {"type": "http", "url": "https://mcp.notion.com/mcp", "headers": {"Authorization": "Bearer x"}}}}"#)
        #expect(vscode?.transport == .http)
        #expect(vscode?.name == "Notion")
        #expect(vscode?.headers == [NameValue(name: "Authorization", value: "Bearer x")])
        // A fragment as docs show it, with a trailing comma.
        let fragment = ConnectionPaste.parse(#""kernel": { "url": "https://mcp.onkernel.com/mcp" },"#)
        #expect(fragment?.name == "Kernel")
        #expect(fragment?.url == "https://mcp.onkernel.com/mcp")
        let bare = ConnectionPaste.parse(#"{"command": "uvx mcp-server-fetch"}"#)
        #expect(bare?.command == "uvx")
        #expect(bare?.args == ["mcp-server-fetch"])
    }

    @Test func proseIsNotAConnection() {
        #expect(ConnectionPaste.parse("") == nil)
        #expect(ConnectionPaste.parse("Add this to your config!") == nil)
        #expect(ConnectionPaste.parse("add this to your config") == nil)
        #expect(ConnectionPaste.parse("my-mcp-server")?.command == "my-mcp-server")
        #expect(ConnectionPaste.parse("acme-mcp --stdio")?.args == ["--stdio"])
        #expect(ConnectionPaste.parse("/usr/local/bin/tool serve")?.name == "Tool")
        #expect(ConnectionPaste.parse("{\"hello\": 1}") == nil)
    }
}

@Suite("Loopback sign-in receiver")
struct LoopbackReceiverTests {
    /// Does not follow the redirect to the app link, so the test can read it.
    final class NoRedirects: NSObject, URLSessionTaskDelegate {
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                        newRequest request: URLRequest) async -> URLRequest? { nil }
    }

    @Test func handsOverTheAnswerAndSendsTheBrowserOn() async throws {
        let got = AsyncStream<[String: String]>.makeStream()
        let receiver = try await LoopbackReceiver.start { answer in
            got.continuation.yield(answer)
            return .redirect(URL(string: "acorn://oauth-done?connection=c1")!)
        }
        defer { receiver.stop() }
        #expect(receiver.redirectURL == "http://127.0.0.1:\(receiver.port)/oauth/callback")

        let session = URLSession(configuration: .ephemeral)
        let (_, response) = try await session.data(from: URL(string: receiver.redirectURL + "?code=c%20d&state=s1&iss=https%3A%2F%2Fauth.example")!, delegate: NoRedirects())
        let http = try #require(response as? HTTPURLResponse)
        #expect(http.statusCode == 302)
        #expect(http.value(forHTTPHeaderField: "Location") == "acorn://oauth-done?connection=c1")
        var answers = got.stream.makeAsyncIterator()
        #expect(await answers.next() == ["code": "c d", "state": "s1", "iss": "https://auth.example"])

        // Microsoft sends the browser to `localhost`, which can mean ::1 first.
        let (_, named) = try await session.data(from: URL(string: "http://localhost:\(receiver.port)/oauth/callback?code=2")!, delegate: NoRedirects())
        #expect((named as? HTTPURLResponse)?.statusCode == 302)
        #expect(await answers.next() == ["code": "2"])

        // Any other path is not answered with the handler.
        let (_, other) = try await session.data(from: URL(string: "http://127.0.0.1:\(receiver.port)/favicon.ico")!)
        #expect((other as? HTTPURLResponse)?.statusCode == 404)
    }

    @Test func aSecondReceiverTakesAnotherPort() async throws {
        let first = try await LoopbackReceiver.start { _ in .page(title: "a", body: "b") }
        defer { first.stop() }
        let second = try await LoopbackReceiver.start { _ in .page(title: "a", body: "b") }
        defer { second.stop() }
        #expect(first.port != second.port)
        #expect(second.port != 0)
    }

    @Test func requestHeads() {
        #expect(LoopbackReceiver.query(ofRequest: "GET /oauth/callback?error=access_denied&error_description=No+thanks HTTP/1.1\r\nHost: x") == ["error": "access_denied", "error_description": "No+thanks"])
        #expect(LoopbackReceiver.query(ofRequest: "POST /oauth/callback?code=1 HTTP/1.1") == nil)
        #expect(LoopbackReceiver.query(ofRequest: "GET /other?code=1 HTTP/1.1") == nil)
    }
}
