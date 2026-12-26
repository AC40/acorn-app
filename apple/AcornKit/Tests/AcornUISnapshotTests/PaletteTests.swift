import AcornFixtures
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

/// What the command palette lists, and the messages it finds.
@MainActor
@Suite("Command palette")
struct PaletteTests {
    private func command(_ title: String, _ subtitle: String? = nil, keywords: String = "") -> PaletteCommand {
        PaletteCommand(id: title, title: title, subtitle: subtitle, icon: .symbol("star", .red), keywords: keywords) {}
    }

    @Test func aTitleWinsOverTheWordsAroundIt() {
        let all = [command("Usage", "All bots", keywords: "files cost"), command("Show Files"), command("Files"), command("Pip", "Reads mail")]
        let titles = { CommandPalette.matching($0, in: all).map(\.title) }
        #expect(titles("files") == ["Files", "Show Files", "Usage"])
        #expect(titles("pip mail") == ["Pip"])
        #expect(titles("  ") == all.map(\.title))
    }

    /// The same words as in the menu bar, with the name of the chat.
    @Test func titlesSayWhatAClickDoes() async {
        let app = await Stage.appWithGroup()
        #if os(iOS)
        app.setWide(true)
        #endif
        app.panelFits = true
        app.showsSidePanel = true
        #expect(CommandPalette.title(.details, MenuState(app: app)) == "Hide Details")
        #expect(CommandPalette.title(.sidebar, MenuState(app: app)) == "Hide Sidebar")
        #expect(CommandPalette.title(.botSettings, MenuState(app: app)) == "Edit Trip…")
        #expect(CommandPalette.title(.renameChat, MenuState(app: app)) == "Rename Trip")
        app.showsSidePanel = false
        app.showsSidebar = false
        #expect(CommandPalette.title(.details, MenuState(app: app)) == "Show Details")
        #expect(CommandPalette.title(.sidebar, MenuState(app: app)) == "Show Sidebar")
    }

    /// The messages of the search before are no answer to this one.
    @Test func aFailedSearchIsSaid() async {
        let app = await Stage.app(), search = AppSearch()
        func ask(_ text: String, _ transport: any HTTPTransport) async -> [String] {
            let store = AcornStore(account: Fixtures.account, transport: transport)
            search.find(text, app: app, store: store, commands: nil)
            await search.ask(app: app, store: store) { nil }
            return search.groups.flatMap(\.rows).compactMap(\.hit?.itemId)
        }
        search.show(only: .messages)
        #expect(await ask("visa", OneHit()) == ["i1"] && search.error == nil && !search.searching)
        #expect(await ask("visas", RefusingTransport(paths: ["/search"])) == [] && search.error?.message == "The server is tired." && !search.searching)
        #expect(await ask("", OneHit()) == [] && search.error == nil)
    }

    private nonisolated struct OneHit: HTTPTransport {
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let hit = SearchHit(botId: "bot_pip", threadId: "t", itemId: "i1", seq: 1, kind: .userMessage, author: Author(type: .user), snippet: "visa", ranges: [], createdAt: .now)
            return (try AcornJSON.encoder.encode(SearchPage(hits: [hit], hasMore: false)),
                    HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }
}
