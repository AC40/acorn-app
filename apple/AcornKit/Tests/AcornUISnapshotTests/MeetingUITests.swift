import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("Meetings in the app", .serialized)
struct MeetingUITests {
    private func stage() async -> (AppModel, AcornStore, FakeRecorder) {
        let app = await Stage.app()
        let store = app.store!
        await store.meetings.load()
        let r = FakeRecorder()
        app.recordings.attach(store)
        app.recordings.recorder = r
        return (app, store, r)
    }

    @Test func aLinkOpensTheMomentAndBackGoesWhereTheUserWas() async {
        let (app, store, _) = await stage()
        #if os(iOS)
        app.isWide = true
        #endif
        let bot = store.bots[0]
        app.selection = .bot(bot.id)
        app.open(meeting: "mtg_kitchen", atMs: 104_000)
        #expect(app.selection == .meeting("mtg_kitchen"))
        #expect(app.meetingTarget?.meetingId == "mtg_kitchen" && app.meetingTarget?.atMs == 104_000)
        #expect(app.pageReturn == .bot(bot.id))
        // From one meeting to another: Back still leads to the chat.
        app.open(meeting: "mtg_file")
        #expect(app.pageReturn == .bot(bot.id))
    }

    /// One strip at a time, and what runs comes before what waits.
    @Test func theStripShowsTheMostUrgentThing() async {
        let (app, _, r) = await stage()
        app.selection = .inbox
        #expect(MeetingStrips.Mode(app) == nil)
        app.recordings.show(.sending(0.2))
        #expect(MeetingStrips.Mode(app)?.kind == "sending")
        // The Meetings page has a row for it.
        app.selection = .meetings
        #expect(MeetingStrips.Mode(app) == nil)
        app.selection = .inbox
        r.call = DetectedCall(id: "c", app: "Slack", appId: "s")
        #expect(MeetingStrips.Mode(app)?.kind == "call")
        _ = await app.recordings.start(.mac)
        #expect(MeetingStrips.Mode(app)?.kind == "recording")
        #expect(r.call == nil)
    }

    @Test func aRefusedPermissionSaysWhyAndLeavesNothing() async {
        let (app, _, r) = await stage()
        r.permissions[.microphone] = .denied
        app.selection = .inbox
        let job = await app.recordings.start(.room)
        #expect(job == nil && app.recordings.current == nil && app.recordings.jobs.isEmpty)
        #expect(app.recordings.problem?.message.contains("microphone") == true)
        #expect(MeetingStrips.Mode(app)?.kind == "problem")
    }

    @Test func thePlayerKeepsAPlaceForEachMeeting() async {
        let before = UserDefaults.standard.object(forKey: MeetingPlayer.placesKey)
        defer { UserDefaults.standard.set(before, forKey: MeetingPlayer.placesKey) }
        let (app, _, _) = await stage()
        let a = MeetingFixtures.meeting("mtg_kitchen"), b = MeetingFixtures.meeting("mtg_file")
        app.meetingPlayer.setPlace(a.id, 61)
        app.meetingPlayer.setPlace(b.id, 5)
        #expect(app.meetingPlayer.place(a) == 61 && app.meetingPlayer.place(b) == 5)
        #expect(MeetingPlayer().place(a) == 61)
    }

    @Test func theCopiedTranscriptNamesSpeakersAndTimes() {
        let m = MeetingFixtures.meeting("mtg_kitchen")
        let lines = MeetingFixtures.decode(MeetingSegments.self, "meeting-transcript").segments
        let text = MeetingView.text(Array(lines.prefix(2)), m).split(separator: "\n")
        #expect(text.count == 2)
        #expect(text[0].hasPrefix("[0:"))
        #expect(text[0].contains(m.speaker(lines[0].speakerId)!.shownName + ": "))
    }

    /// Three hours of talk: the line at a moment is found at once.
    @Test func aLongTranscriptFindsItsLine() {
        let lines = MeetingFixtures.longTranscript(3000).segments
        let clock = ContinuousClock()
        let t = clock.measure { for i in stride(from: 0, to: 3000, by: 3) { #expect(MeetingLines.index(at: i * 3600 + 100, in: lines) == i) } }
        #expect(t < .seconds(1))
    }

    @Test func deletingAMeetingCanBeTakenBack() async throws {
        let (app, store, _) = await stage()
        let m = try #require(store.meetings.meeting("mtg_kitchen"))
        try await app.delete(.meeting(m))
        #expect(store.meetings.meeting(m.id) == nil && store.meetings.deleted.contains(m.id))
        #expect(app.undo?.run != nil)
    }

    /// A card or a link can lead to a meeting that is gone: that is known, not an error to show.
    @Test func aMeetingTheServerDoesNotHaveIsKnownAsDeleted() async throws {
        let (_, store, _) = await stage()
        await #expect(throws: AcornError.self) { try await store.meetings.open("mtg_of_last_month") }
        #expect(store.meetings.deleted.contains("mtg_of_last_month"))
    }
}
