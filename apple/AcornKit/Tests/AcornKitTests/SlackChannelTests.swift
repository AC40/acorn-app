import Foundation
import Testing
@testable import AcornKit

@Suite struct SlackChannelTests {
    static func channel(_ slack: String) throws -> Channel {
        try AcornJSON.decoder.decode(Channel.self, from: Data(#"{"id":"c","kind":"slack","name":"Acme","botId":"b","enabled":true,"status":{"state":"connected"},"slack":\#(slack),"createdAt":"2026-03-04T09:00:00Z","updatedAt":"2026-03-04T09:00:00Z"}"#.utf8))
    }

    @Test func aChannelHasAChatOnceSomebodyIsLinked() throws {
        let new = try Self.channel(#"{"team":"Acme","user":null,"openUrl":null,"linkCode":"abc","linkExpiresAt":"2026-03-04T09:30:00Z"}"#)
        #expect(new.isChat && !new.hasChat && new.slack?.linkCode == "abc" && new.slack?.sendNotifications == false)
        let linked = try Self.channel(#"{"team":"Acme","user":{"id":"U1","name":"Acme","linkedAt":"2026-03-04T09:10:00Z"},"openUrl":"https://slack.com/app_redirect?app=A1&team=T1"}"#)
        #expect(linked.hasChat && linked.slack?.user?.id == "U1")
    }

    @Test func aSwitchSendsNothingElse() throws {
        let json = String(decoding: try AcornJSON.encoder.encode(ChannelInput(slack: SlackInput(sendApprovals: true))), as: UTF8.self)
        #expect(json == #"{"slack":{"sendApprovals":true}}"#)
    }

    @Test func theSourceOfAMessage() throws {
        let s = try AcornJSON.decoder.decode(MessageSource.self, from: Data(#"{"kind":"slack","channelId":"c","ref":"D1:1.2"}"#.utf8))
        #expect(s.kind == .slack && s.from == nil)
    }
}
