import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("Features that are off")
@MainActor
struct FeatureTests {
    private func app(off: [Feature] = []) async -> (AppModel, AcornStore) {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: [])
        store.featureStates = FeatureStates(off: off.map(\.rawValue))
        return (AppModel(store: store), store)
    }

    @Test func untilTheServerSaysItEverythingIsOn() {
        let store = Fixtures.store()
        store.featureStates = nil
        #expect(Feature.allCases.allSatisfy(store.has))
    }

    /// A refused change must not leave a switch that lies.
    @Test func aRefusedSwitchGoesBack() async {
        struct Refuses: HTTPTransport {
            func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
                (Data(#"{"error":{"code":"internal","message":"No."}}"#.utf8), HTTPURLResponse(url: request.url!, statusCode: 500, httpVersion: nil, headerFields: nil)!)
            }
        }
        let store = AcornStore(account: Fixtures.account, transport: Refuses())
        store.featureStates = FeatureStates(off: ["pages"])
        await #expect(throws: (any Error).self) { try await store.setFeature(.meetings, on: false) }
        #expect(store.featureStates?.off == ["pages"])
    }

    @Test func itsPageLeavesTheLibraryButThePinStays() async throws {
        let (app, store) = await app(off: [.pages, .routines])
        #expect(!app.library.shown.contains(.pages) && !app.library.shown.contains(.routines))
        #expect(app.library.shown.contains(.files))
        #expect(!app.library.pinned.contains(.pages) && !app.library.more.contains(.pages))

        var p = LibraryPrefs()
        p.hidden = [.pages]
        let d = try #require(UserDefaults(suiteName: "library-test-\(UUID())"))
        p.save(d)
        #expect(LibraryPrefs.load(d).pinned.contains(.pages))
        store.featureStates = FeatureStates()
        #expect(app.library.shown.contains(.pages))
    }

    @Test func itsActionsDoNothing() async {
        let (app, store) = await app()
        #expect(app.canPerform(.pages) && app.canPerform(.skills))
        store.featureStates = FeatureStates(off: ["pages"])
        #expect(!app.canPerform(.pages) && app.canPerform(.skills))
    }

    @Test func settingsFindTheSwitches() {
        for q in ["turn off meetings", "disable voice", "hide pages"] {
            let found = SettingsCatalog.search(q, in: SettingsCatalog.entries(mac: true)).first?.title
            #expect(found?.hasSuffix("On or Off") == true, "\(q): \(found ?? "nothing")")
        }
    }
}

@Suite("Access for all bots")
@MainActor
struct AllBotsTests {
    @Test func allSomeNone() async {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: [])
        let ids = store.bots.map(\.id)
        #expect(ids.count > 1)
        #expect(store.share(of: ids) == .all)
        #expect(store.share(of: [ids[0]]) == .some)
        #expect(store.share(of: [String]()) == .none)
        // A bot that is gone counts for nothing.
        #expect(store.share(of: ["gone"]) == .none)
    }

    @Test func aLongGroupFolds() {
        let items = (0..<80).map { AccessItem.secret("s\($0)") }
        let part = AccessPart(.secrets, all: items, open: false)
        #expect(part?.items.count == 8 && part?.rest.count == 72 && part?.foldTitle == "Show 72 More")
        #expect(AccessPart(.secrets, all: items, open: true)?.items.count == 80)
        // Two more rows are not worth a click.
        #expect(AccessPart(.secrets, all: Array(items.prefix(10)), open: false)?.folds == false)
        #expect(AccessPart(.secrets, all: [], open: false) == nil)
    }

    @Test func theFilterLooksAtNamesAndAtWhoHasIt() async throws {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: [])
        let forSome = AccessItem.connection("conn_gmail"), forAll = AccessItem.connection("conn_github")
        #expect(AccessFilter(query: "GMA").matches(forSome, store))
        #expect(!AccessFilter(query: "xyzzy").matches(forSome, store))
        func lists(_ item: AccessItem) -> [AccessFilter.Show] { AccessFilter.Show.allCases.filter { AccessFilter(show: $0).matches(item, store) } }
        #expect(lists(forSome) == [.everything, .some])
        #expect(lists(forAll) == [.everything])
        var c = try #require(store.connections.first { $0.id == "conn_gmail" })
        c.id = "conn_unused"
        c.botIds = []
        store.apply(.connectionUpdated(c))
        #expect(lists(.connection(c.id)) == [.everything, .none])
    }
}
