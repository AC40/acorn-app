import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Skills, commands, mentions")
struct SkillDecodingTests {
    func decode<T: Decodable>(_ t: T.Type, _ json: String) throws -> T { try AcornJSON.decoder.decode(T.self, from: Data(json.utf8)) }

    @Test func fixturesDecode() throws {
        let skills = try decode([Skill].self, String(decoding: Fixtures.data("skills"), as: UTF8.self))
        #expect(skills.count == 3)
        #expect(skills[0].source == .user && skills[2].source == .bot)
        #expect(skills[0].updatedAt != nil)
        let commands = try decode([AgentCommand].self, String(decoding: Fixtures.data("commands"), as: UTF8.self))
        #expect(commands.map(\.name) == ["compact", "review", "init"])
        #expect(commands[1].hint == "pr number" && commands[0].hint == nil)
    }

    @Test func skillDetailHasContentAtTheTop() throws {
        let s = try decode(Skill.self, #"{"name":"x","description":"d","path":"/p","source":"user","createdAt":"2026-12-18T10:00:00Z","updatedAt":"2026-12-18T10:00:00Z","content":"---\nname: x\n---\nbody"}"#)
        #expect(s.content?.hasSuffix("body") == true)
    }

    @Test func toleratesMissingAndOddFields() throws {
        let s = try decode(Skill.self, #"{"name":"x","source":"plugin","createdAt":"yesterday"}"#)
        #expect(s.description == "" && s.source == .unknown && s.createdAt == nil)
        // ACP's own shape: the hint inside `input`, and a slash in the name.
        let c = try decode(AgentCommand.self, #"{"name":"/review","description":"Review","input":{"hint":"pr"}}"#)
        #expect(c.name == "review" && c.hint == "pr")
        let empty = try decode(AgentCommand.self, #"{"name":"x","hint":""}"#)
        #expect(empty.hint == nil && empty.description == "")
    }

    @Test func listsMayBeWrappedAndDropBadEntries() throws {
        let wrapped = try decode(FlexibleList<Skill>.self, #"{"skills":[{"name":"a"},{"nope":1},{"name":"b"}]}"#)
        #expect(wrapped.items.map(\.name) == ["a", "b"])
        let bare = try decode(FlexibleList<AgentCommand>.self, #"[{"name":"a"}]"#)
        #expect(bare.items.count == 1)
    }

    @Test func eventsDecode() throws {
        let e1 = try decode(EventEnvelope.self, #"{"type":"skills.changed","seq":4,"data":{"name":"x","action":"deleted"}}"#)
        guard case .skillsChanged(let s) = e1.event else { Issue.record("not skills.changed"); return }
        #expect(s.name == "x" && s.action == "deleted")
        let e2 = try decode(EventEnvelope.self, #"{"type":"bot.commands","seq":5,"data":{"botId":"b1","commands":[{"name":"compact","description":"c","hint":null}]}}"#)
        guard case .botCommands(let c) = e2.event else { Issue.record("not bot.commands"); return }
        #expect(c.botId == "b1" && c.commands?.first?.name == "compact")
        let e3 = try decode(EventEnvelope.self, #"{"type":"bot.commands","data":{"botId":"b1"}}"#)
        if case .botCommands(let c) = e3.event { #expect(c.commands == nil) } else { Issue.record("not bot.commands") }
    }

    @Test func mentionsRoundTrip() throws {
        let req = SendMessageRequest(text: "hi @Pac", mentions: [Mention(kind: .bot, id: "b1", label: "Pac")])
        // Key order in the encoder's output is not fixed: compare the parsed object.
        let object = try JSONSerialization.jsonObject(with: try AcornJSON.encoder.encode(req)) as? [String: Any]
        let sent = object?["mentions"] as? [[String: String]]
        #expect(sent == [["kind": "bot", "id": "b1", "label": "Pac"]])
        let plain = String(decoding: try AcornJSON.encoder.encode(SendMessageRequest(text: "hi")), as: UTF8.self)
        #expect(!plain.contains("mentions"))
        let data = try decode(UserMessageData.self, #"{"attachments":[],"voice":false,"mentions":[{"kind":"file","id":"shared:/a.md","label":"a.md"},{"kind":"project","id":"p"}]}"#)
        #expect(data.mentions.count == 2)
        #expect(data.mentions[0].kind == .file && data.mentions[1].kind == .unknown && data.mentions[1].label == "p")
        #expect(try decode(UserMessageData.self, #"{"attachments":[]}"#).mentions.isEmpty)
        #expect(Mention.fileId(root: .bot("b1"), path: "/x.md") == "bot:b1:/x.md")
        #expect(Mention.fileId(root: .shared, path: "/x.md") == "shared:/x.md")
    }

    @Test @MainActor func storeLoadsSkillsAndCommands() async {
        let store = Fixtures.store()
        await store.refreshAll()
        #expect(store.skills.map(\.name) == ["pdf-summary", "trip-planner", "weekly-review"])
        await store.loadCommands(botId: "bot_pip")
        #expect(store.agentCommands["bot_pip"]?.count == 3)
        store.apply(.botCommands(BotCommandsEvent(botId: "bot_pip", commands: [AgentCommand(name: "only")])))
        #expect(store.agentCommands["bot_pip"]?.map(\.name) == ["only"])
        store.apply(.skillsChanged(SkillsChangedEvent(name: "trip-planner", action: "deleted")))
        #expect(!store.skills.contains { $0.name == "trip-planner" })
    }

    struct Missing: HTTPTransport {
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            (Data(#"{"error":{"code":"not_found","message":"No."}}"#.utf8), HTTPURLResponse(url: request.url!, statusCode: 404, httpVersion: nil, headerFields: nil)!)
        }
    }

    @Test func olderServerGivesEmptyLists() async throws {
        let api = APIClient(baseURL: URL(string: "http://x")!, token: "t", transport: Missing())
        #expect(try await api.skills().isEmpty)
        #expect(try await api.commands(bot: "b").isEmpty)
    }
}

@Suite("Composer tokens")
struct ComposerTokenTests {
    func trig(_ s: String) -> ComposerTrigger? {
        // "|" marks the cursor; without one it is at the end.
        if let r = s.range(of: "|") {
            let text = s.replacingCharacters(in: r, with: "")
            return ComposerTokens.trigger(in: text, cursor: text.index(text.startIndex, offsetBy: s.distance(from: s.startIndex, to: r.lowerBound)))
        }
        return ComposerTokens.trigger(in: s)
    }

    @Test func slashOnlyAtTheStart() {
        #expect(trig("/")?.kind == .command)
        #expect(trig("/mo")?.query == "mo")
        #expect(trig("  /mo")?.kind == .command)
        #expect(trig("hi /mo") == nil)
        #expect(trig("/home/x") == nil)
        #expect(trig("1/2") == nil)
    }

    @Test func argumentsAfterALeadingCommand() {
        let t = trig("/model son")
        #expect(t?.kind == .argument(command: "model") && t?.query == "son")
        #expect(trig("/effort ")?.query == "")
        #expect(trig("/Model x")?.kind == .argument(command: "model"))
        #expect(trig("/model a\nb") == nil)
    }

    @Test func skillsAndMentions() {
        #expect(trig("use $tr")?.kind == .skill)
        #expect(trig("use $tr")?.query == "tr")
        #expect(trig("$") != nil)
        #expect(trig("costs $5") == nil)
        #expect(trig("a$b") == nil)
        #expect(trig("ask @pa")?.kind == .mention)
        #expect(trig("ask @notes/plan.md")?.query == "notes/plan.md")
        #expect(trig("mail me@example.com") == nil)
        #expect(trig("ask @pa and") == nil)
    }

    @Test func cursorInTheMiddle() {
        let t = trig("ask @pa| about it")
        #expect(t?.kind == .mention && t?.query == "pa")
        #expect(trig("ask @pa |about it") == nil)
        #expect(trig("/sto|p now")?.kind == .command)
    }

    @Test func rangeCoversTheToken() {
        let text = "hi @fo"
        let t = ComposerTokens.trigger(in: text)!
        #expect(String(text[t.range]) == "@fo")
        let arg = "/model op"
        let a = ComposerTokens.trigger(in: arg)!
        #expect(String(arg[a.range]) == "op")
    }

    @Test func leadingSlashCommand() {
        #expect(ComposerTokens.slashCommand(in: "/model sonnet 4")! == ("model", "sonnet 4"))
        #expect(ComposerTokens.slashCommand(in: " /STOP ")! == ("stop", ""))
        #expect(ComposerTokens.slashCommand(in: "/home/x is big") == nil)
        #expect(ComposerTokens.slashCommand(in: "hello /model") == nil)
        #expect(ComposerTokens.slashCommand(in: "/") == nil)
    }

    @Test func mentionsFollowTheText() {
        let pac = Mention(kind: .bot, id: "b1", label: "Pac")
        let file = Mention(kind: .file, id: "shared:/a.md", label: "a.md")
        #expect(ComposerTokens.activeMentions([pac, file, pac], in: "ask @Pac about @a.md") == [pac, file])
        #expect(ComposerTokens.activeMentions([pac, file], in: "ask @Pa about @a.md") == [file])
        #expect(ComposerTokens.activeMentions([Mention(kind: .unknown, id: "x", label: "x")], in: "@x").isEmpty)
    }

    @Test func skillTokensLikeTheServer() {
        func names(_ s: String) -> [String] { ComposerTokens.skillTokens(in: s).map { String(s[$0]) } }
        #expect(names("$trip-planner to Rome, $weekly-review") == ["$trip-planner", "$weekly-review"])
        #expect(names("costs $5 and $HOME") == [])
        #expect(names("a$b ($pdf)") == ["$pdf"])
        #expect(names("$$x") == [])
    }

    @Test func fuzzyOrder() {
        #expect(FuzzyMatch.score("", "x") != nil)
        let model = FuzzyMatch.score("mo", "model")!, memory = FuzzyMatch.score("mo", "memory")
        #expect(memory == nil || model > memory!)
        #expect(FuzzyMatch.score("rev", "weekly-review")! < FuzzyMatch.score("rev", "review")!)
        #expect(FuzzyMatch.score("wr", "weekly-review") != nil)
        #expect(FuzzyMatch.score("zz", "model") == nil)
        #expect(FuzzyMatch.score("plan", "thursday-plan.md")! > 0)
    }

    @Test func scheduleGuess() {
        #expect(ScheduleDraft.guess(from: "check my inbox every morning") == .dailyAt(hour: 8, minute: 0))
        #expect(ScheduleDraft.guess(from: "every 2 hours look at the build") == .everyHours(2))
        #expect(ScheduleDraft.guess(from: "weekdays at 9:30 summarise the news") == .weekly(days: [1, 2, 3, 4, 5], hour: 9, minute: 30))
        #expect(ScheduleDraft.guess(from: "daily at 6pm, plan tomorrow") == .dailyAt(hour: 18, minute: 0))
        #expect(ScheduleDraft.guess(from: "every monday at 7 review the week") == .weekly(days: [1], hour: 7, minute: 0))
        #expect(ScheduleDraft.guess(from: "every 30 minutes ping the server") == .everyMinutes(30))
        #expect(ScheduleDraft.guess(from: "write a haiku") == nil)
    }
}
