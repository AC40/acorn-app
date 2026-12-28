import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("Things from outside", .serialized)
struct TravelTests {
    @Test func aSkillSaysWhatToKnowBeforeItIsInstalled() {
        let run = SkillFile(path: "run.sh", program: true)
        #expect(ImportSkillCard.notes(ImportSkill(name: "a"), updates: false).isEmpty)
        #expect(ImportSkillCard.notes(ImportSkill(name: "a", files: [run]), updates: false) == ["It has a program. A bot that uses this skill can run it."])
        #expect(ImportSkillCard.notes(ImportSkill(name: "a", installed: true), updates: false).count == 1)
        #expect(ImportSkillCard.notes(ImportSkill(name: "a", installed: true), updates: true).isEmpty)
        #expect(ImportSkillCard.notes(ImportSkill(name: "a", installed: true, edited: true), updates: true) == ["You changed this skill after its import. Your changes are replaced."])
        #expect(ImportSkillCard.notes(ImportSkill(name: "a", files: [run], installed: true, same: true), updates: false).isEmpty)
    }

    @Test func aProgramAmongTheFoldedFilesIsNamed() {
        let notes = (1...15).map { SkillFile(path: "\($0).md") }
        let folded = SkillFileRows.fold(notes + [SkillFile(path: "run.sh", program: true), SkillFile(path: "SKILL.md")], showsAll: false).folded
        #expect(folded.map(\.path) == ["12.md", "13.md", "14.md", "15.md", "run.sh"])
        #expect(SkillFileRows.warningAboutHiddenPrograms(in: folded) == "1 program")
        #expect(SkillFileRows.warningAboutHiddenPrograms(in: notes) == nil)
    }

    @Test func onlySkillsCanBeDropped() {
        #expect(SkillPick(URL(string: "https://github.com/a/b")!) != nil)
        #expect(SkillPick(URL(string: "http://github.com/a/b")!) == nil)
        #expect(SkillPick(URL(fileURLWithPath: "/x/skill.zip")) != nil && SkillPick(URL(fileURLWithPath: "/x/photo.png")) == nil)
        #expect(SkillPick(FileManager.default.temporaryDirectory) != nil)
    }

    @Test func aBotFileOpensItsSheet() async throws {
        let app = await Stage.app()
        app.handle(url: URL(fileURLWithPath: "/x/notes.txt"))
        #expect(app.importingBot == nil)
        app.handle(url: URL(fileURLWithPath: "/x/Atlas.ACORNBOT"))
        #expect(app.importingBot?.url?.lastPathComponent == "Atlas.ACORNBOT")
        #expect(!BotFile.fits(URL(string: "https://example.com/a.acornbot")!))
    }

    @Test func menusShareAndImportOnlyWithEveryRight() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        app.selection = .bot(store.bots[0].id)
        #expect(app.perform(.shareBot) && app.sharingBot?.id == store.bots[0].id)
        #expect(app.perform(.importBot) && app.importingBot != nil)
        store.deviceRights = .approve
        #expect(!app.canPerform(.shareBot) && !app.canPerform(.importBot))
    }

    @Test func aBotFromAFileStartsWithNothing() async throws {
        let store = try #require(await Stage.app().store)
        let offer = try await store.api.openBotFile(Data())
        let yes = BotInstall(name: offer.name)
        #expect(BotAbility.allCases.allSatisfy { !yes.permissions[$0] } && yes.connections.isEmpty && yes.secrets.isEmpty && yes.skills.isEmpty)
        #expect(BotAbility.allCases.filter { offer.permissions[$0] } == [.shell, .network])
        #expect(offer.connections.map(BotFileReview.about) == ["Requested, not configured yet.", "Not requested, but shared with all bots."])
        #expect(BotFileReview.brainNote(offer, name: "GPT-5.5")?.contains("not configured here") == true)
        #expect(BotFileReview.origin(offer.source) == nil && offer.memories.isEmpty)
    }

    @Test func aBotFromElsewhereSaysWhereItComesFrom() async throws {
        let store = try #require(await Stage.app().store)
        let offer = try await store.api.openBotLink("grok.com/marketplace/bots/desk-owl")
        #expect(offer.source.kind == .grok && offer.memories.count == 8)
        #expect(BotFileReview.origin(offer.source) == "A Grok Bot, made by Mira Stone")
        #expect(BotFileReview.origin(.init(kind: .hermes, author: "")) == "A Hermes agent")
        #expect(BotFileReview.origin(.init(kind: .answer, author: "Ada")) == "As the bot described itself")
        #expect(BotFileReview.brainNote(offer, name: nil) == nil)
        let yes = BotInstall(name: offer.name)
        #expect(yes.memories && BotAbility.allCases.allSatisfy { !yes.permissions[$0] })
        let sent = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(yes)) as? [String: Any]
        #expect(sent?["memories"] as? Bool == true)
    }

    @Test func anOlderServerGivesAPlainFile() throws {
        let old = ##"{"id":"a","name":"Atlas","avatar":{"colors":["#5B8DEF"],"seed":1},"permissions":{}}"##
        let offer = try AcornJSON.decoder.decode(BotImport.self, from: Data(old.utf8))
        #expect(offer.source.kind == .acorn && offer.memories.isEmpty)
        let new = ##"{"id":"a","name":"Atlas","avatar":{"colors":["#5B8DEF"],"seed":1},"permissions":{},"source":{"kind":"a later one"}}"##
        #expect(try AcornJSON.decoder.decode(BotImport.self, from: Data(new.utf8)).source.kind == .acorn)
    }

    @Test func onlyAnAddressOfABotIsRead() {
        for yes in ["grok.com/marketplace/bots/desk-owl", " https://grok.com/marketplace/bots/desk-owl ", "x.ai/bot/Ab3_xY-9kQ", "https://grok.com/product/bot/Ab3_xY-9kQ", "https://github.com/ada/agent", "WWW.GitHub.com/ada/agent/tree/main/x"] {
            #expect(BotFile.isAddress(yes), "\(yes)")
        }
        for no in ["", "grok.com/", "x.ai", "https://github.com/", "example.com/bot", "http://grok.com/marketplace/bots/x", "look at grok.com/marketplace/bots/x", "desk owl"] {
            #expect(!BotFile.isAddress(no), "\(no)")
        }
    }

    @Test func thePromptAsksForEveryPartTheServerReads() {
        for key in ["name", "role", "instructions", "memories", "routines", "prompt", "cron", "timezone", "skills", "description", "connections", "secrets", "abilities", "commands", "internet"] {
            #expect(BotImportText.question.contains("\"\(key)\""), "\(key)")
        }
        #expect(BotImportText.question.contains("Never write the value of a password"))
    }

    @Test func theTemplatesButtonNamesTheChosenOne() async throws {
        let store = try #require(await Stage.app().store)
        await store.loadTemplates()
        let template = try #require(store.templates.first)
        #expect(NewBotSheet.templatesTitle(nil) == "Start from a Template")
        #expect(NewBotSheet.templatesTitle(template) == "Template: \(template.name)")
    }

    @Test func whatIsKnownOrSecretStartsUnticked() async throws {
        let store = try #require(await Stage.app().store)
        let list = try await store.api.readMemoryImport("x", bot: nil)
        let drafts = MemoryImportSheet.drafts(list)
        #expect(drafts.map(\.on) == [true, true, true, false, false, true])
        #expect(MemoryImportSheet.summary(drafts, leftOut: 3) == "6 things found. 2 are unticked, see why below them. 3 more did not fit: import them in a second round. A star means the bot always has it in mind.")
        var empty = drafts[0]
        empty.item.text = " \n"
        #expect(!empty.isSaved)
        let tick = store.memoriesTick
        try await store.saveMemoryImport(list.items, bot: nil)
        #expect(store.memoriesTick != tick)
    }
}

@Suite("Pictures of things from outside", .serialized, .pictures)
struct TravelPictures {
    let p = Snapshot.platform

    func size(_ w: CGFloat, _ h: CGFloat) -> CGSize {
        #if os(macOS)
        CGSize(width: w, height: h)
        #else
        Stage.sheet
        #endif
    }

    @Test func skillPictures() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        let offer = try await store.api.openSkillImport(url: "https://github.com/example/skills")
        #expect(offer.skills.count == 3)
        func record(_ name: String, _ s: CGSize, @ViewBuilder _ v: () -> some View) async {
            await Snapshot.record("\(p)-travel-\(name)", size: s, settle: 0.8) { v().environment(app).environment(store) }
        }
        await record("skill-add", size(600, 620)) { SkillEditor() }
        await record("skill-choose", size(600, 620)) { SkillReview(offer: offer) }
        var one = offer
        one.skills = [offer.skills[0]]
        await record("skill-update", size(600, 620)) { SkillReview(offer: one, updates: true) }
        await record("skill-page", size(600, 620)) { SkillDetail(name: "trip-planner") }
        await record("skill-file", size(680, 600)) { SkillFileSheet(file: offer.skills[0].files[0]) { try await store.api.skillImportFile("i", skill: "s", path: "p") } }
    }

    @Test func botPictures() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        let offer = try await store.api.openBotFile(Data())
        func record(_ name: String, _ s: CGSize, @ViewBuilder _ v: () -> some View) async {
            await Snapshot.record("\(p)-travel-\(name)", size: s, settle: 0.8) { v().environment(app).environment(store) }
        }
        await record("bot-share", size(580, 900)) { ShareBotSheet(botId: store.bots[0].id) }
        await record("bot-choose", size(620, 680)) { ImportBotSheet(pick: BotFilePick()) }
        var yes = BotInstall(name: offer.name, brain: store.bots[0].brain)
        yes.permissions.network = true
        await record("bot-import", size(620, 2000)) { BotFileReview(offer: offer, yes: .constant(yes)).background(AcornColor.canvas) }
        await record("bot-new", size(720, 700)) { NewBotSheet() }
        await record("bot-new-templates", size(720, 700)) { NewBotSheet(showsTemplates: true) }
        await record("bot-choose-link", size(620, 680)) { ImportBotSheet(pick: BotFilePick(), source: .link) }
        await record("bot-choose-ask", size(620, 680)) { ImportBotSheet(pick: BotFilePick(), source: .ask) }
        let elsewhere = try await store.api.openBotLink("https://grok.com/marketplace/bots/desk-owl")
        await record("bot-import-elsewhere", size(620, 1900)) { BotFileReview(offer: elsewhere, yes: .constant(BotInstall(name: elsewhere.name, brain: store.bots[0].brain))).background(AcornColor.canvas) }
    }

    @Test func memoryPictures() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        let bot = store.bots[0].id
        let list = try await store.api.readMemoryImport("x", bot: bot)
        func record(_ name: String, _ s: CGSize, @ViewBuilder _ v: () -> some View) async {
            await Snapshot.record("\(p)-travel-\(name)", size: s, settle: 0.8) { v().environment(app).environment(store) }
        }
        await record("memory-ask", size(600, 660)) { MemoryImportSheet(botId: bot) }
        await record("memory-check", size(600, 760)) { MemoryImportSheet(botId: bot, found: list) }
        await record("memory-page", size(560, 760)) { ScrollView { MemoryListView(botId: bot).padding(20) }.background(AcornColor.canvas) }
    }
}
