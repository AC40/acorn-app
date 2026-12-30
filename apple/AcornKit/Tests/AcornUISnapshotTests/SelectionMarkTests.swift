#if os(macOS)
import AcornFixtures
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Marks of a selection", .serialized)
struct SelectionMarkTests {
    private func buttons(_ view: some View, _ size: CGSize) async throws -> [VoiceOverNode] {
        VoiceOverTree.wake()
        let window = Steady.window(view, size: size, dark: false)
        await Snapshot.spin(0.5)
        _ = VoiceOverTree.elements(of: window)
        await Snapshot.spin(0.3)
        func all(_ e: VoiceOverNode) -> [VoiceOverNode] { [e] + e.children.flatMap(all) }
        return all(VoiceOverNode(object: try #require(window.contentView))).filter { $0.isElement && $0.role == .button }
    }

    @Test func theChosenBotOfAShareSaysSo() async throws {
        let store = Fixtures.store()
        await store.refreshAll()
        let space = SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-mark-\(UUID().uuidString)"))
        let model = ShareSheetModel(space: space, credentials: nil, authenticator: FakeAuthenticator())
        let chats = Array(store.glance.chats.prefix(3))
        model.show(.ready, content: ShareContent(texts: ["Hello"]), chats: chats)
        model.chosen = chats[1].id
        let found = try await buttons(ShareSheetView(model: model), CGSize(width: 420, height: 700))
        for chat in chats {
            let row = try #require(found.first { $0.label?.hasPrefix(chat.name) == true }, "\(chat.name) is no button")
            #expect(row.isSelected == (chat.id == model.chosen), "\(chat.name)")
        }
    }

    @Test func theChosenRecordingSaysSo() async throws {
        let app = await Stage.app()
        app.recordings.attach(app.store!)
        app.recordings.recorder = FakeRecorder(sources: [.mac, .room])
        let found = try await buttons(RecordSheet().environment(app).environment(app.store!), CGSize(width: 520, height: 560))
        for (title, isChosen) in [("Record this call", true), ("Record a talk", false)] {
            let row = try #require(found.first { $0.label?.hasPrefix(title) == true }, "\(title) is no button")
            #expect(row.isSelected == isChosen, "\(title)")
        }
    }

    @Test func aMemoryToImportSaysIfItIsTicked() async throws {
        let app = await Stage.app(), store = try #require(app.store)
        let list = try await store.api.readMemoryImport("x", bot: nil), drafts = MemoryImportSheet.drafts(list)
        let found = try await buttons(MemoryImportSheet(botId: store.bots[0].id, found: list).environment(app).environment(store), CGSize(width: 600, height: 900))
        #expect(Set(drafts.map(\.on)).count == 2)
        for draft in drafts {
            let row = try #require(found.first { $0.label == "Remember: \(draft.item.text)" }, "\(draft.item.text) has no button")
            #expect(row.value == (draft.on ? "On" : "Off") && row.isEnabled, "\(draft.item.text)")
        }
    }
}
#endif
