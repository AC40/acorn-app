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
        app.selection = .library(.meetings)
        #expect(MeetingStrips.Mode(app) == nil)
        app.selection = .inbox
        r.call = DetectedCall(id: "c", app: "Slack", appId: "s")
        #expect(MeetingStrips.Mode(app)?.kind == "call")
        _ = await app.recordings.start(.mac)
        #expect(MeetingStrips.Mode(app)?.kind == "recording")
        #expect(r.call == nil)
    }

    /// The server gives a call its title only when the app sends none.
    @Test func notesOfACallLeaveTheTitleToTheServer() async throws {
        let (app, store, r) = await stage()
        r.call = DetectedCall(id: "c", app: "Slack", appId: "s")
        await app.takeNotes(of: try #require(r.call))
        let job = try #require(app.recordings.current)
        #expect(job.title.isEmpty && job.app == "Slack" && job.shownTitle == "Slack call")
        while job.meetingId == nil { try await Task.sleep(for: .milliseconds(10)) }
        // The stand-in server names a meeting as the request does, else "New call".
        #expect(store.meetings.meeting(job.meetingId)?.title == "New call")
        app.recordings.discard(job)
    }

    #if os(macOS)
    /// The keyboard can go at once and come back while the field opens: only a later loss ends the edit.
    @Test func theFieldOfAnActionEndsOnceWithItsWords() async throws {
        var ends: [String?] = []
        let host = NSHostingView(rootView: ActionEditor(text: "Call Mia") { ends.append($0) }.frame(width: 300, height: 60))
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 300, height: 60), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = host
        func field() async throws -> NSTextView {
            for _ in 0..<100 where !(window.firstResponder is NSTextView) { await Snapshot.spin(0.02) }
            return try #require(window.firstResponder as? NSTextView)
        }
        _ = try await field()
        window.makeFirstResponder(nil)
        let again = try await field()
        #expect(ends.isEmpty)
        await Snapshot.spin(1)
        #expect(again.selectedRange() == NSRange(location: 8, length: 0))
        again.insertText(" today", replacementRange: again.selectedRange())
        window.makeFirstResponder(nil)
        for _ in 0..<100 where ends.isEmpty { await Snapshot.spin(0.02) }
        window.contentView = nil
        await Snapshot.spin(0.1)
        #expect(ends == ["Call Mia today"])
    }
    #endif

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

    /// The line at a moment is found without a look at each one before it.
    @Test func aLongTranscriptFindsItsLine() {
        let long = MeetingFixtures.longTranscript(8000).segments, short = Array(long.prefix(500))
        for i in stride(from: 0, to: long.count, by: 7) { #expect(MeetingLines.index(at: i * 3600 + 100, in: long) == i) }
        func find(in lines: [MeetingSegment]) -> Duration {
            fastest { for i in stride(from: 0, to: lines.count, by: lines.count / 500) { _ = MeetingLines.index(at: i * 3600 + 100, in: lines) } }
        }
        let few = find(in: short), many = find(in: long)
        // 16 times the lines, and as many questions.
        #expect(many < few * 6, "\(few) in 500 lines, \(many) in 8000")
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
