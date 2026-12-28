import AcornKit
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

struct MeetingRoute: Hashable, Identifiable {
    var id: String
}

public struct MeetingTarget: Hashable, Sendable {
    public var meetingId: String
    public var atMs: Int
    public var token = UUID()
}

public enum MeetingSheet: Hashable, Identifiable, Sendable {
    case sendBot(String)
    case record
    public var id: Self { self }
}

extension SidebarItem {
    var isMeeting: Bool {
        switch self {
        case .library(.meetings), .meeting: true
        default: false
        }
    }
}

extension AppModel {
    static var recordingsDirectory: URL? {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?.appendingPathComponent("Acorn/Recordings")
    }

    func rememberReturn() {
        switch selection {
        case .page, .meeting: break
        default: pageReturn = selection
        }
    }

    public func open(meeting id: String, atMs: Int? = nil) {
        if let parent {
            parent.open(meeting: id, atMs: atMs)
            parent.showMainWindow?()
            return
        }
        if let atMs { meetingTarget = MeetingTarget(meetingId: id, atMs: atMs) }
        uncover()
        if isWide {
            rememberReturn()
            selection = .meeting(id)
            return
        }
        #if os(iOS)
        if phoneTab == .library, phoneLibraryPage?.isMeeting == true {
            if phoneLibraryPage != .meeting(id) { phoneLibraryPath.append(MeetingRoute(id: id)) }
        } else {
            phoneMeeting = id
        }
        #endif
    }

    func showMeetings() {
        selection = .library(.meetings)
        phoneTab = .library
        #if os(iOS)
        phoneLibraryPath = NavigationPath([LibraryPage.meetings])
        #endif
    }

    func openMeetingSettings(_ group: String? = nil) {
        settingsTarget = SettingsTarget(.meetings, group: group)
        settingsToken += 1
        #if os(macOS)
        root.openSettingsWindow?()
        #else
        if isWide { showsPadSettings = true } else { phoneTab = .settings }
        phoneMeeting = nil
        phoneSettingsPath = [.meetings]
        #endif
    }

    func startRecording(_ source: RecordingSource, title: String = "", botId: String? = nil, app call: DetectedCall? = nil) async -> Bool {
        let language = store?.meetings.setup?.settings.language ?? ""
        let job = await recordings.start(source, title: title, botId: botId, language: language.isEmpty ? nil : language, app: call)
        guard job != nil else { return false }
        Haptics.success()
        if let botId { rememberRecordingBot(botId) }
        return true
    }

    private func rememberRecordingBot(_ id: String) {
        guard let meetings = store?.meetings, let setup = meetings.setup, setup.settings.botId != id else { return }
        Task { try? await meetings.update(MeetingSettingsPatch(botId: id)) }
    }

    var recordingBotId: String? {
        guard let store, let job = recordings.current, job.accountId == store.account.id else { return nil }
        return (store.bot(store.meetings.meeting(job.meetingId)?.botId) ?? store.bot(job.botId) ?? store.bot(store.notesBotId))?.id
    }

    var showsRecordingBanner: Bool {
        guard let recordingBotId else { return true }
        return recordingBotId == (isWide ? currentChat?.id : phoneTab == .bots ? phonePath.first?.id : nil)
    }

    func takeNotes(of call: DetectedCall) async { _ = await startRecording(.mac, app: call) }
}

extension View {
    func meetingSheets(_ app: AppModel, store: AcornStore) -> some View {
        sheet(item: Binding(get: { app.meetingSheet }, set: { app.meetingSheet = $0 })) { s in
            Group {
                switch s {
                case .sendBot(let link): SendBotSheet(link: link)
                case .record: RecordSheet()
                }
            }
            .environment(store).environment(app)
        }
        .modifier(MeetingUpkeep(app: app, store: store))
    }
}

private struct MeetingUpkeep: ViewModifier {
    var app: AppModel
    var store: AcornStore

    func body(content: Content) -> some View {
        content
            .task(id: store.account.id) {
                await store.meetings.load()
                await store.meetings.loadSetup()
            }
            .onChange(of: Offer(wanted: store.has(.meetings) && (store.meetings.setup?.settings.offerOnMac ?? true), here: app.recordings.recorder != nil), initial: true) { _, o in
                if o.here { app.recordings.recorder?.offersCalls = o.wanted }
            }
            .onAppear {
                #if os(iOS)
                app.recordings.keepAwake = { SendingTime.shared.set($0) }
                #endif
            }
    }

    private struct Offer: Equatable { var wanted: Bool; var here: Bool }
}

#if os(iOS)
@MainActor private final class SendingTime {
    static let shared = SendingTime()
    private var task = UIBackgroundTaskIdentifier.invalid

    func set(_ on: Bool) {
        if on, task == .invalid {
            task = UIApplication.shared.beginBackgroundTask(withName: "Send a recording") { [weak self] in
                MainActor.assumeIsolated { self?.set(false) }
            }
        } else if !on, task != .invalid {
            UIApplication.shared.endBackgroundTask(task)
            task = .invalid
        }
    }
}
#endif
