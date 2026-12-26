import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

/// Skills, bots and notes that come from somebody else.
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
        // Only a file of this device.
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
        #expect(offer.connections.map(BotFileReview.about) == ["It asks for this, and you don’t have it. You can add it later.", "It does not ask for this, but all your bots can use it."])
        #expect(BotFileReview.brainNote(offer, name: "GPT-5.5").contains("not set up here"))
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
        // Taller than the sheet, to see all of it.
        await record("bot-import", size(620, 2000)) { BotFileReview(offer: offer, yes: .constant(yes)).background(AcornColor.canvas) }
        await record("bot-new", size(720, 700)) { NewBotSheet() }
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
