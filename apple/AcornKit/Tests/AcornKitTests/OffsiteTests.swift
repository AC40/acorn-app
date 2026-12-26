import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite("Copies in another place")
@MainActor
struct OffsiteTests {
    static func overview(_ offsite: String) -> String {
        #"{"backups":[],"settings":{"every":"daily","time":"03:30","weekday":0,"keep":7,"maxBytes":1},"nextAt":null,"disk":null,"used":0,"job":{"kind":"copy","step":"x","progress":0,"startedAt":null,"canCancel":true},"last":null,"lastRestore":null\#(offsite)}"#
    }
    static let status = #","offsite":{"on":true,"kind":"sftp","folder":"acorn","keep":14,"host":"nas.local","port":2222,"user":"backup","signIn":"key","endpoint":"","region":"","bucket":"","accessKey":"","hasPassword":true,"hasLogin":false,"publicKey":"ssh-ed25519 AAAA acorn-backups","hostKey":"SHA256:abc","state":"failed","code":"unreachable","message":"No answer.","hint":"Is it on?","lastOkAt":"2026-12-22T03:30:00Z","lastTryAt":null}"#

    func read(_ json: String) throws -> BackupOverview { try AcornJSON.decoder.decode(BackupOverview.self, from: Data(json.utf8)) }

    @Test func aStatusIsRead() throws {
        let o = try read(Self.overview(Self.status))
        let s = try #require(o.offsite)
        #expect(o.job?.kind == .copy)
        #expect(s.isSetUp && s.needsAttention && s.signIn == .key && s.keep == 14 && s.lastOkAt != nil)
        #expect(s.place == "backup@nas.local:2222")
    }

    @Test func anOlderServerHasNone() throws {
        #expect(try read(Self.overview("")).offsite == nil)
    }

    @Test func aNewerServerMayKnowMore() throws {
        let s = try #require(try read(Self.overview(#","offsite":{"on":true,"kind":"webdav","signIn":"card","state":"thinking"}"#)).offsite)
        #expect(s.state == .waiting && !s.isSetUp && !s.needsAttention)
    }

    @Test func thePlaceOfAStorageIsItsBucket() throws {
        var s = try #require(try read(Self.overview(Self.status)).offsite)
        s.kind = .s3
        s.bucket = "mine"
        s.endpoint = "https://s3.example.com"
        #expect(s.place == "mine at s3.example.com")
    }

    /// What is not changed is not sent: a missing password stays as it is.
    @Test func aPatchHoldsOnlyWhatChanges() throws {
        let data = try AcornJSON.encoder.encode(OffsitePatch(keep: 30))
        #expect(String(decoding: data, as: UTF8.self) == #"{"keep":30}"#)
    }
}
