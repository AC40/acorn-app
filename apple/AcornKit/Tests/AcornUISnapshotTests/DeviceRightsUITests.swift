import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("A limited device")
@MainActor
struct DeviceRightsUITests {
    fileprivate static func app(_ rights: DeviceRights?) async -> (AppModel, AcornStore) {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: [])
        store.deviceRights = rights
        return (AppModel(store: store), store)
    }

    @Test func aDeviceWithEveryRightLosesNothing() async {
        for rights in [nil, DeviceRights.all] {
            let (app, _) = await Self.app(rights)
            #expect(SettingsCategory.allCases.allSatisfy { app.pages($0) == $0.sections })
            #expect(app.searchSettings("app lock") == SettingsCatalog.search("app lock") && !app.searchSettings("secrets").isEmpty)
            #expect(app.canPerform(.newBot) && app.canPerform(.files) && app.canPerform(.secrets))
        }
    }

    @Test func pagesAndActions() async {
        let (app, store) = await Self.app(.chat)
        app.selection = .bot(store.bots[0].id)
        for action: AppAction in [.newBot, .newGroup, .files, .usage, .secrets, .connections, .brain, .botSettings, .memory, .routines, .meetings, .skills] {
            #expect(!app.canPerform(action), "\(action)")
        }
        #expect(app.canPerform(.inbox) && app.canPerform(.pages) && app.canPerform(.settings) && app.canPerform(.pinChat))
        #expect(app.library.shown.allSatisfy { [.tasks, .pages].contains($0) })
        let pages = Set(SettingsCategory.allCases.flatMap(app.pages))
        #expect(pages.contains(.server) && pages.contains(.appearance))
        #expect(pages.isDisjoint(with: [.features, .access, .secrets, .connections, .agents, .rules, .backup, .thisMac]))
        // No title of a group without pages.
        #expect(app.settingsCategories == [.app, .server, .about])
        store.deviceRights = .approve
        #expect(app.pages(.bots) == [.rules])
        #expect(app.settingsCategories == [.app, .bots, .server, .about])
    }

    /// Search leads only to what the device has.
    @Test func search() async {
        let (app, _) = await Self.app(.approve)
        #expect(!app.searchSettings("dark mode").isEmpty)
        #expect(!app.searchSettings("face id high risk").isEmpty)
        for q in ["secrets", "pairing qr code", "safety check", "memory", "backup"] {
            #expect(app.searchSettings(q).allSatisfy { if case .settings(let t) = $0.place { app.store!.shows(t.section) } else { false } }, "\(q)")
        }
        app.openSettings(.init(.secrets))
        #expect(app.settingsTarget?.section == .devices)
    }
}

@Suite("Pictures of a limited device", .pictures)
struct DeviceRightsPictures {
    @Test func pictures() async {
        for rights in [DeviceRights.all, .chat] {
            let (app, store) = await DeviceRightsUITests.app(rights)
            await Snapshot.record("server-settings-\(rights.rawValue)", size: CGSize(width: 400, height: 900)) {
                ServerSettings().padding(16).environment(app).environment(store)
            }
            await Snapshot.record("approval-\(rights.rawValue)", size: CGSize(width: 375, height: 360)) {
                ApprovalCard(request: store.approvals.first { $0.isPermission }!).padding(12).environment(app).environment(store)
            }
        }
    }
}
