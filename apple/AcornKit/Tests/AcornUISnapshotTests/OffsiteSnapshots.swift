import AcornBlob
import AcornFixtures
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

/// Pictures of "Copy to another place": every state, the setup and the list.
@MainActor
@Suite("Offsite pictures", .serialized, .pictures)
struct OffsiteSnapshots {
    let p = Snapshot.platform

    func overview(_ change: (inout OffsiteStatus) -> Void) throws -> BackupOverview {
        let json = #"{"backups":[],"settings":{"every":"daily","time":"03:30","weekday":0,"keep":7,"maxBytes":10737418240},"nextAt":"2026-12-25T03:30:00Z","disk":null,"used":0,"job":null,"last":null,"lastRestore":null,"offsite":{"on":false,"kind":"sftp","folder":"","keep":14,"host":"","port":22,"user":"","signIn":"password","endpoint":"","region":"","bucket":"","accessKey":"","hasPassword":false,"hasLogin":false,"state":"off"}}"#
        var o = try AcornJSON.decoder.decode(BackupOverview.self, from: Data(json.utf8))
        change(&o.offsite!)
        return o
    }

    func nas(_ s: inout OffsiteStatus) {
        s.on = true
        s.host = "nas.local"
        s.user = "backup"
        s.folder = "acorn-backups"
        s.hasPassword = true
        s.hasLogin = true
        s.state = .ok
        s.lastOkAt = Date(timeIntervalSinceNow: -7200)
        s.hostKey = "SHA256:N9S7fs7eNFr/eueOdKSVLHJZS3NXR4O3nWrPqTbeY1w"
    }

    @Test func states() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        #if os(macOS)
        let page = CGSize(width: 620, height: 460), sheet = CGSize(width: 540, height: 620)
        #else
        let page = CGSize(width: 375, height: 640), sheet = Stage.sheet
        #endif
        func record(_ what: String, _ size: CGSize, @ViewBuilder _ v: () -> some View) async {
            await Snapshot.record("\(p)-offsite-\(what)", size: size) { v().environment(app).environment(store).font(TextScale.font(size: 13, weight: nil, design: nil)) }
        }
        let states: [(String, BackupOverview)] = [
            ("empty", try overview { _ in }),
            ("ok", try overview(nas)),
            ("failed", try overview {
                nas(&$0)
                $0.state = .failed
                $0.code = "host_key_changed"
                $0.message = "The server shows another key than before."
                $0.hint = "Did you set it up again? Then trust the new key."
            }),
        ]
        for (name, o) in states {
            store.setBackups(o)
            await record(name, page) { ScrollView { OffsiteGroup(status: o.offsite!, overview: o).padding(16) } }
        }
        let key = try overview {
            nas(&$0)
            $0.signIn = .key
            $0.publicKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIM+gu4gN8eVb0rE1XI/tKcMhQx93ol2JLVLX5Ysx4Shm acorn-backups"
        }
        store.setBackups(key)
        await record("setup-key", sheet) { OffsiteSetupSheet(status: key.offsite!) }
        let s3 = try overview { $0.kind = .s3 }
        store.setBackups(s3)
        await record("setup-s3", sheet) { OffsiteSetupSheet(status: s3.offsite!) }
        await record("copies", sheet) {
            OffsiteCopiesSheet(copies: (0..<4).map { OffsiteCopy(name: "\($0)", size: 48_000_000 + Int64($0) * 911, createdAt: Date(timeIntervalSince1970: 1_798_000_000 - Double($0) * 86_400), own: $0 < 3) })
        }
    }
}
