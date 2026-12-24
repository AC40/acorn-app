import AcornBlob
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// Pictures of the backup, history and Telegram sheets, which need a click on
/// a menu in the app.
@MainActor
@Suite("Upkeep pictures", .serialized)
struct UpkeepSnapshots {
    let p = Snapshot.platform

    func decode<T: Decodable>(_ json: String) -> T { try! AcornJSON.decoder.decode(T.self, from: Data(json.utf8)) }

    var backup: Backup {
        decode(#"{"id":"b1","kind":"manual","createdAt":"2026-12-22T17:40:00Z","size":378514,"locked":false,"manifest":{"createdAt":"2026-12-22T17:40:00Z","serverName":"Home","hostname":"h","version":"1","totals":{"bots":3,"groups":1,"messages":1240,"routines":4,"memories":31,"secrets":2},"files":18,"hasKey":false}}"#)
    }

    var versions: [InstructionVersion] {
        let old = "You help with home and travel.\nBe short.\nAsk before you book anything.\n" + (1...12).map { "Rule \($0): keep it simple." }.joined(separator: "\n")
        let new = old.replacingOccurrences(of: "Be short.", with: "Be short and always name the price.") + "\nWrite dates as 24 December."
        return [InstructionVersion(version: 3, text: old, author: .init(kind: .user), restoredFrom: 1, createdAt: Date(timeIntervalSince1970: 1_798_000_000)),
                InstructionVersion(version: 2, text: new, author: .init(kind: .bot, id: "bot_pip", name: "Pip"), createdAt: Date(timeIntervalSince1970: 1_797_900_000)),
                InstructionVersion(version: 1, text: old, author: .init(kind: .user), createdAt: Date(timeIntervalSince1970: 1_797_000_000))]
    }

    @Test func sheets() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        var bot = try #require(store.bots.first)
        let list = versions
        bot.instructions = list[0].text
        let theme = AcornTheme.current
        defer { AcornTheme.current = theme; TextScale.current = 1 }
        #if os(macOS)
        let looks: [(String, AcornTheme, CGFloat)] = [("acorn", .acorn, 1), ("glass", .glass, 1), ("quiet150", .quiet, 1.5)]
        func size(_ w: CGFloat, _ h: CGFloat) -> CGSize { CGSize(width: w * (1 + (TextScale.current - 1) * 0.6), height: h * (1 + (TextScale.current - 1) * 0.6)) }
        #else
        let looks: [(String, AcornTheme, CGFloat)] = [("acorn", .acorn, 1), ("quiet", .quiet, 1), ("glass", .glass, 1)]
        func size(_ w: CGFloat, _ h: CGFloat) -> CGSize { Stage.sheet }
        #endif
        for (name, look, scale) in looks {
            AcornTheme.current = look
            TextScale.current = scale
            let schemes: Snapshot.Schemes = look == .quiet ? .light : .both
            func record(_ what: String, _ s: CGSize, @ViewBuilder _ v: () -> some View) async {
                await Snapshot.record("\(p)-upkeep-\(what)-\(name)", size: s, schemes: schemes) {
                    // As `acornThemed` does at the root.
                    v().environment(app).environment(store).font(TextScale.font(size: 13, weight: nil, design: nil))
                }
            }
            await record("restore", size(540, 520)) { BackupRestoreSheet(backup: backup) {} }
            await record("download", size(480, 420)) { BackupDownloadSheet(backup: backup) }
            await record("unlock", size(460, 320)) { BackupUnlockSheet(backup: backup) }
            await record("version", size(620, 560)) { InstructionVersionSheet(bot: bot, versions: list, version: list[1]) { _ in } }
            await record("telegram", size(540, 600)) { TelegramSetupSheet() }
            await record("job", size(560, 110)) {
                BackupJobRow(job: BackupJob(kind: .restore, step: "Checking the backup", progress: 0.4, startedAt: nil, canCancel: true)) {}.acornSurface().padding(8)
            }
        }
    }
}
