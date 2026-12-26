import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// The rows of the menu above the message field.
@MainActor
struct SuggestionBuilderTests {
    private func builder(_ handle: String = "pip", _ kind: ThreadKind = .chat) async throws -> SuggestionBuilder {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: [])
        store.turnSettings = TurnSettings()
        return SuggestionBuilder(store: store, bot: try #require(store.bot(handle)), voiceAvailable: kind.isChat, files: [], kind: kind)
    }

    private func group(_ handles: String...) -> BotGroup {
        BotGroup(id: "grp", name: "Trip", memberIds: handles.map { Fixtures.bot($0).id }, threadId: "thr_grp", createdAt: Date(), updatedAt: Date())
    }

    private func groups(_ b: SuggestionBuilder, _ kind: ComposerTrigger.Kind, _ query: String = "") -> [SuggestionGroup] {
        b.groups(for: ComposerTrigger(kind: kind, query: query, range: query.startIndex..<query.endIndex))
    }

    private func brain(_ row: Suggestion?) throws -> Brain {
        guard case .brain(let brain) = try #require(row).action else { throw AcornError(code: "test", message: "Not a model row") }
        return brain
    }

    // MARK: Commands

    @Test func aChatHasEveryCommandAndOtherThreadsAFew() async throws {
        let chat = try await builder()
        #expect(Set(AcornCommand.allCases.filter(chat.isAvailable)) == Set(AcornCommand.allCases))
        let inGroup = try await builder("pip", .group(group("pip", "scout")))
        #expect(Set(AcornCommand.allCases.filter(inGroup.isAvailable)) == [.stop, .files, .attach, .dictate, .new, .help])
        let work: [ThreadKind] = [.side(SideChat(id: "s", botId: Fixtures.bot("pip").id, threadId: "side-1")), .task(try TaskViewTests.task("t", "running"))]
        for kind in work {
            let b = try await builder("pip", kind)
            #expect(Set(AcornCommand.allCases.filter(b.isAvailable)) == [.stop, .files, .attach, .dictate])
        }
    }

    @Test func aCommandNeedsSomethingToWorkOn() async throws {
        // Fern is idle and its model has no levels.
        var b = try await builder("fern")
        #expect(!b.isAvailable(.stop))
        #expect(!b.isAvailable(.effort))
        b.voiceAvailable = false
        #expect(!b.isAvailable(.voice))
        #expect(b.isAvailable(.dictate))
    }

    /// `/clear` is another name of Acorn's `/fresh`: the agent's would never be reached.
    @Test func anAgentCommandBehindOneOfAcornsIsNotListed() async throws {
        let b = try await builder()
        b.store.apply(.botCommands(BotCommandsEvent(botId: b.bot.id, commands: [AgentCommand(name: "compact"), AgentCommand(name: "clear"), AgentCommand(name: "review")])))
        let list = groups(b, .command)
        #expect(list.map(\.title) == ["Acorn", "Claude Agent", "Skills"])
        #expect(list[1].items.map(\.title) == ["/review"])
    }

    @Test func theBestMatchComesFirstAndWithoutAQueryTheListsOwnOrder() async throws {
        let b = try await builder()
        #expect(groups(b, .command).first?.items.map(\.title) == AcornCommand.allCases.map { "/" + $0.rawValue })
        // "/settings" starts with it, "/files" only holds the letters.
        let s = try #require(groups(b, .command, "s").first).items
        #expect(s.prefix(3).map(\.title) == ["/side", "/stop", "/settings"])
        #expect(groups(b, .command, "zzz").isEmpty)
    }

    // MARK: Members

    @Test func aGroupListsEveryoneThenItsMembersTheLeadFirst() async throws {
        let b = try await builder("pip", .group(group("scout", "pip")))
        let rows = try #require(groups(b, .mention).first).items
        #expect(rows.map(\.title) == ["Everyone", "Scout", "Pip"])
        #expect(rows[1].subtitle.hasPrefix("Leads · "))
        #expect(!rows[2].subtitle.hasPrefix("Leads"))
        #expect(groups(b, .mention, "pi").flatMap(\.items).map(\.title) == ["Pip"])
    }

    // MARK: Models and levels

    @Test func theFavoritesThenTheBotsOwnSource() async throws {
        let list = groups(try await builder("scout"), .argument(command: "model"))
        #expect(list.prefix(3).map(\.title) == ["Favorites", "Codex", "Claude Agent"])
        #expect(list[0].items.map(\.title) == ["Opus 5.5"])
        #expect(!list[2].items.contains { $0.title == "Opus 5.5" })
        #expect(list.flatMap(\.items).filter(\.isCurrent).map(\.title) == ["GPT-5.2 Codex"])
    }

    @Test func aModelKeepsOnlyTheOptionsItHas() async throws {
        var b = try await builder()
        func sonnet() throws -> Brain { try brain(groups(b, .argument(command: "model"), "Sonnet 5.5").flatMap(\.items).first { $0.id.contains("claude-acp") }) }
        b.bot.brain.options = ["effort": "high", "fast_mode": "true"]
        #expect(try sonnet().options == ["effort": "high"])
        b.bot.brain.options = ["effort": "max"]
        #expect(try sonnet().options == nil)
    }

    @Test func theLevelTheBotHasIsMarked() async throws {
        var b = try await builder()
        func current() -> [String] { groups(b, .argument(command: "effort")).flatMap(\.items).filter(\.isCurrent).map(\.id) }
        #expect(groups(b, .argument(command: "effort")).flatMap(\.items).map(\.title) == ["Low", "Medium", "High", "X-High", "Max", "Default"])
        #expect(current() == ["effort:high"])
        b.bot.brain.options = ["effort": "default"]
        #expect(current() == ["effort:default"])
    }

    /// The hint is a word of the agent. It may be any, also "current".
    @Test func anAgentsHintDoesNotMarkARow() async throws {
        let b = try await builder()
        b.store.apply(.botCommands(BotCommandsEvent(botId: b.bot.id, commands: [AgentCommand(name: "diff", hint: "current")])))
        let row = try #require(groups(b, .command, "diff").first?.items.first)
        #expect(row.trailing == "current")
        #expect(!row.isCurrent)
    }

    @Test func wordsNameAModelOnlyWhenOneFitsBest() async throws {
        let b = try await builder()
        #expect(b.bestModel("opus")?.model == "claude-opus-5-5")
        #expect(b.bestModel("GPT-5.2")?.model == "gpt-5.2")
        // Claude Agent and Anthropic both have it.
        #expect(b.bestModel("claude-sonnet-5-5") == nil)
        #expect(b.bestModel("zzz") == nil)
    }
}
