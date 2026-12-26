import AcornBlob
import AcornFixtures
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

/// Pictures of the groups on Settings › Server & Devices.
@MainActor
@Suite("Server pictures", .serialized, .pictures)
struct ServerSnapshots {
    let p = Snapshot.platform

    func record(_ what: String, _ app: AppModel, height: CGFloat = 460, @ViewBuilder _ v: () -> some View) async throws {
        let store = try #require(app.store)
        #if os(macOS)
        let size = CGSize(width: 620, height: height)
        #else
        let size = CGSize(width: 375, height: height + 180)
        #endif
        await Snapshot.record("\(p)-server-\(what)", size: size) {
            ScrollView { v().padding(16) }.environment(app).environment(store).font(TextScale.font(size: 13, weight: nil, design: nil))
        }
    }

    @Test func check() async throws {
        let app = await Stage.app()
        let fine = [ServerCheck(id: "database", name: "Database", state: .ok, message: "answers, with 4 bots (form 31)"),
                    ServerCheck(id: "disk", name: "Disk", state: .ok, message: "19.2 GB of 193 GB is free"),
                    ServerCheck(id: "node", name: "node", state: .ok, message: "v26.15.0 (/usr/bin/node)")]
        let problems = [ServerCheck(id: "brains", name: "Brains", state: .fail, message: "No agent or model is ready, so bots cannot answer", hint: "Install an agent and sign in, or add an API key.", page: .agents),
                        ServerCheck(id: "key", name: "Key of the vault", state: .warn, message: "Other users of this machine can read the key", hint: "Only Acorn should read it.", canFix: true, command: "chmod 600 x"),
                        ServerCheck(id: "sandbox", name: "Sandbox", state: .warn, message: "Bots run without a sandbox: bubblewrap (bwrap) is not installed", hint: "They can read the data folder of Acorn. After a change, start Acorn again.", command: "sudo apt-get install bubblewrap")]
        try await record("check-fine", app) { ServerCheckGroup(checks: fine, showsAll: true) }
        try await record("check-problems", app, height: 560) { ServerCheckGroup(checks: fine + problems) }
        try await record("check-loading", app, height: 200) { ServerCheckGroup() }
    }

    @Test func addresses() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        store.addresses = ServerAddresses(told: [URL(string: "http://192.168.1.20:7777")!, URL(string: "http://100.101.2.3:7777")!, URL(string: "https://acorn.example.com")!], proves: true)
        try await record("addresses", app, height: 380) { ServerAddressGroup() }
        await Snapshot.record("\(p)-server-addresses-add", size: p == "macos" ? CGSize(width: 480, height: 400) : CGSize(width: 375, height: 600)) {
            AddAddressSheet(text: "https://acorn.example.com", error: ServerRoute.stranger).environment(app).environment(store)
        }
    }

    @Test func diagnostics() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        let text = Diagnostics.text(app: .init(version: "0.4.0 (530)", system: "macOS 26.1", device: "Mac", server: "0.4.0"), server: .text("""
        Server
          Acorn 0.4.0 on linux/amd64
          running for 26h12m0s

        Checks
          ok: Database: answers, with 4 bots (form 31)
          warn: Backups: Automatic backups are off

        Log
          12-25 00:01:15 INFO engine: turn started turn=#Z74CB7 bot=#EY3NS0 cause=user brain=acp
          12-25 00:01:17 WARN api: a request failed route=GET /api/bots/{id} status=500 ms=12 request=r1f22ab90
        """), unread: [])
        try await record("diagnostics", app, height: 240) { DiagnosticsGroup(detailed: false) }
        #if os(macOS)
        let size = CGSize(width: 640, height: 560)
        #else
        let size = CGSize(width: 375, height: 780)
        #endif
        for (name, shown) in [("text", text), ("loading", nil)] as [(String, String?)] {
            await Snapshot.record("\(p)-server-diagnostics-\(name)", size: size) { DiagnosticsSheet(text: shown).environment(app).environment(store) }
        }
    }

    @Test func update() async throws {
        let app = await Stage.app()
        func status(_ change: (inout ServerUpdate) -> Void) throws -> ServerUpdate {
            var s = try AcornJSON.decoder.decode(ServerUpdate.self, from: Data(#"{"version":"0.3.0","latest":"0.4.0","newer":true,"checkedAt":"2026-12-24T09:00:00Z","can":true,"busy":[],"state":"idle","at":null}"#.utf8))
            change(&s)
            return s
        }
        let states: [(String, ServerUpdate)] = [
            ("offer", try status { $0.busy = ["Pip", "2 tasks"] }),
            ("newest", try status { $0.latest = "0.3.0"; $0.newer = false }),
            ("command", try status { $0.can = false; $0.reason = "This server was installed for the whole machine, so it may not change its own program."; $0.hint = "Run the command on the server. The app comes back by itself."; $0.command = "sudo acorn update" }),
            ("waiting", try status { $0.state = .waiting; $0.busy = ["Pip"] }),
            ("running", try status { $0.state = .running; $0.to = "0.4.0"; $0.step = "Making a backup" }),
            ("failed", try status { $0.state = .failed; $0.to = "0.4.0"; $0.message = "The new version does not start (it does not answer). 0.3.0 runs again as before" }),
        ]
        for (name, s) in states { try await record("update-\(name)", app, height: 200) { ServerUpdateGroup(status: s) } }
        try await record("update-auto", app, height: 240) { ServerUpdateGroup(status: try! status { $0.canAuto = true; $0.auto = true }) }
        try await record("update-nightlies-off", app, height: 320) { ServerUpdateGroup(status: try! status { $0.canAuto = true; $0.canNightlies = true }) }
        try await record("update-nightlies", app, height: 320) { ServerUpdateGroup(status: try! status { $0.latest = "0.4.1-nightly.1234"; $0.canAuto = true; $0.auto = true; $0.canNightlies = true; $0.nightlies = true }) }
        try await record("update-auto-hint", app, height: 330) { ServerUpdateGroup(status: try! status { $0.can = false; $0.reason = "This server was installed for the whole machine, so it may not change its own program."; $0.command = "sudo acorn update"; $0.autoHint = "Run the installer on the server once more. It adds what nightly updates need, and keeps everything else."; $0.autoCommand = "curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | sudo bash" }) }
        try await record("update-question", app, height: 240) { AutoUpdateQuestion(status: try! status { $0.canAuto = true }) }
        // The notice and its details.
        func notice(_ change: (inout ServerUpdate) -> Void) throws -> UpdateNotice {
            let defaults = try #require(UserDefaults(suiteName: "pictures-\(UUID().uuidString)"))
            return UpdateNotice(found: AppUpdate(latest: "0.4.0"), defaults: defaults, appVersion: "0.3.0", status: try status(change)) { nil }
        }
        let notices: [(String, UpdateNotice)] = [
            ("offer", try notice { $0.canAuto = true }),
            ("busy", try notice { $0.busy = ["Pip", "2 tasks"] }),
            ("docker", try notice { $0.can = false; $0.reason = "This server runs in Docker, where the image is updated."; $0.command = "docker compose pull && docker compose up -d" }),
            ("waiting", try notice { $0.state = .waiting; $0.busy = ["Pip"] }),
            ("running", try notice { $0.state = .running; $0.to = "0.4.0"; $0.step = "Making a backup" }),
            ("failed", try notice { $0.state = .failed; $0.to = "0.4.0"; $0.message = "The new version does not start (it does not answer). 0.3.0 runs again as before" }),
        ]
        for (name, n) in notices {
            try await record("notice-\(name)", app, height: 420) {
                VStack(alignment: .leading, spacing: 20) {
                    UpdateNoticeButton(notice: n).frame(width: 260)
                    UpdateDetails(notice: n) {}.frame(width: 340).acornSurface()
                }
            }
        }
        try await record("update-away", app, height: 200) { ServerUpdateGroup(status: states[4].1, away: true) }
    }
}
