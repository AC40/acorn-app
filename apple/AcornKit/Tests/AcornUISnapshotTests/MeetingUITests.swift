#if os(macOS)
import AppKit
#endif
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
        app.open(meeting: "mtg_file")
        #expect(app.pageReturn == .bot(bot.id))
    }

    @Test func theStripShowsTheMostUrgentThing() async throws {
        let (app, _, r) = await stage()
        app.selection = .inbox
        #expect(MeetingStrips.Mode(app) == nil)
        app.recordings.show(.sending(0.2))
        #expect(MeetingStrips.Mode(app)?.kind == "sending")
        app.selection = .library(.meetings)
        #expect(MeetingStrips.Mode(app) == nil)
        app.selection = .inbox
        r.call = DetectedCall(id: "c", app: "Slack", appId: "s")
        #expect(MeetingStrips.Mode(app)?.kind == "call")
        _ = await app.recordings.start(.mac)
        app.open(chat: try #require(app.recordingBotId))
        #expect(MeetingStrips.Mode(app)?.kind == "recording")
        #expect(r.call == nil)
    }

    @Test func onlyTheBotThatRecordsHasTheBanner() async throws {
        let (app, store, _) = await stage()
        let writer = store.bots[1], other = store.bots[0]
        #expect(await app.startRecording(.mac, botId: writer.id))
        #expect(app.recordingBotId == writer.id)
        app.open(chat: other.id)
        #expect(MeetingStrips.Mode(app)?.kind != "recording")
        app.open(chat: writer.id)
        #expect(MeetingStrips.Mode(app)?.kind == "recording")
        app.chatPrefs.unreadOnly = true
        app.open(chat: other.id)
        #expect(app.visibleChats.contains { $0.id == writer.id })
        app.chatPrefs.unreadOnly = false
        app.recordings.discard(try #require(app.recordings.current))
        #expect(app.recordingBotId == nil)
    }

    @Test func aRecordingWithoutAKnownBotKeepsTheBannerEverywhere() async throws {
        let (app, store, _) = await stage()
        _ = await app.recordings.start(.mac)
        store.bots = []
        app.selection = .inbox
        #expect(app.recordingBotId == nil && MeetingStrips.Mode(app)?.kind == "recording")
    }

    @Test func theNextRecordingGoesToTheLastChosenBot() async throws {
        let (app, store, _) = await stage()
        await store.meetings.loadSetup()
        let chosen = try #require(store.bots.last { $0.id != store.notesBotId })
        #expect(await app.startRecording(.mac, botId: chosen.id))
        try await until("the choice is kept") { store.notesBotId == chosen.id }
        app.recordings.discard(try #require(app.recordings.current))
        app.recordings.recorder = FakeRecorder()
        #expect(await app.startRecording(.mac))
        #expect(app.recordingBotId == chosen.id)
    }

    @Test func notesOfACallLeaveTheTitleToTheServer() async throws {
        let (app, store, r) = await stage()
        r.call = DetectedCall(id: "c", app: "Slack", appId: "s")
        await app.takeNotes(of: try #require(r.call))
        let job = try #require(app.recordings.current)
        #expect(job.title.isEmpty && job.app == "Slack" && job.shownTitle == "Slack call")
        try await until("the meeting is there") { job.meetingId != nil }
        #expect(store.meetings.meeting(job.meetingId)?.title == "New call")
        app.recordings.discard(job)
    }

    #if os(macOS)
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

    @Test func aLongTranscriptFindsItsLine() {
        let long = MeetingFixtures.longTranscript(8000).segments, short = Array(long.prefix(500))
        for i in stride(from: 0, to: long.count, by: 7) { #expect(MeetingLines.index(at: i * 3600 + 100, in: long) == i) }
        func find(in lines: [MeetingSegment]) -> Duration {
            fastest { for i in stride(from: 0, to: lines.count, by: lines.count / 500) { _ = MeetingLines.index(at: i * 3600 + 100, in: lines) } }
        }
        let few = find(in: short), many = find(in: long)
        #expect(many < few * 6, "\(few) in 500 lines, \(many) in 8000")
    }

    #if os(macOS)
    @Test func withVeryLargeTextARunningMeetingFillsTheWidth() async throws {
        let (app, store, _) = await stage()
        try await LivePageWidth.fills(app, store)
    }
    #endif

    @Test func deletingAMeetingCanBeTakenBack() async throws {
        let (app, store, _) = await stage()
        let m = try #require(store.meetings.meeting("mtg_kitchen"))
        try await app.delete(.meeting(m))
        #expect(store.meetings.meeting(m.id) == nil && store.meetings.deleted.contains(m.id))
        #expect(app.undo?.run != nil)
    }

    @Test func aMeetingTheServerDoesNotHaveIsKnownAsDeleted() async throws {
        let (_, store, _) = await stage()
        await #expect(throws: AcornError.self) { try await store.meetings.open("mtg_of_last_month") }
        #expect(store.meetings.deleted.contains("mtg_of_last_month"))
    }
}

#if os(macOS)
@Suite("Scroll bars that always show", .serialized)
struct ScrollBarsThatAlwaysShow {
    @Test(.alone) func withVeryLargeTextARunningMeetingFillsTheWidthBesideThem() async throws {
        UserDefaults.standard.setVolatileDomain(["AppleShowScrollBars": "Always"], forName: UserDefaults.argumentDomain)
        try #require(NSScroller.preferredScrollerStyle == .legacy)
        let app = await Stage.app(), store = try #require(app.store)
        await store.meetings.load()
        try await LivePageWidth.fills(app, store)
    }
}

private enum LivePageWidth {
    static func fills(_ app: AppModel, _ store: AcornStore) async throws {
        let meeting = try #require(store.meetings.meeting("mtg_live")), lines = store.meetings.transcript(meeting.id)
        await lines.load()
        let page = LivePage(meeting: meeting, lines: lines, target: .constant(nil)).environment(app).environment(store).environment(\.dynamicTypeSize, .accessibility5)
        let size = CGSize(width: 402, height: 874), window = Steady.window(page, size: size, dark: false)
        defer { window.contentView = nil }
        func scrollers(_ view: NSView) -> [NSScrollView] { ((view as? NSScrollView).map { [$0] } ?? []) + view.subviews.flatMap(scrollers) }
        let root = try #require(window.contentView)
        try await until("the page and its transcript are there") { scrollers(root).count >= 2 }
        await Snapshot.spin(0.2)
        root.layoutSubtreeIfNeeded()
        for scroller in scrollers(root) {
            let room = scroller.enclosingScrollView?.contentView.bounds.width ?? size.width
            let bar = scroller.scrollerStyle == .legacy ? NSScroller.scrollerWidth(for: .regular, scrollerStyle: .legacy) : 0
            let width = scroller.frame.width, content = scroller.documentView?.frame.width ?? 0
            #expect(scroller.scrollerStyle == NSScroller.preferredScrollerStyle)
            #expect(abs(width - room) < 1 && abs(content - (room - bar)) < 1, "\(width) wide with \(content) of content, in \(room) with a bar of \(bar)")
        }
    }
}
#endif
