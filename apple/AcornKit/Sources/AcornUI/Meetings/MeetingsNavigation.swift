import AcornKit
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// A meeting to push on the iPhone (Library › Meetings).
struct MeetingRoute: Hashable, Identifiable {
    var id: String
}

/// A moment an open meeting shows: a search hit, a link, a chapter.
public struct MeetingTarget: Hashable, Sendable {
    public var meetingId: String
    public var atMs: Int
    public var token = UUID()
}

/// The sheets that start something.
public enum MeetingSheet: Hashable, Identifiable, Sendable {
    /// Send a bot to a call, with the link when there is one already.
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
    /// Where recordings wait until the server has them.
    static var recordingsDirectory: URL? {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?.appendingPathComponent("Acorn/Recordings")
    }

    /// Before a page or a meeting takes the window: what "Back" shows again.
    func rememberReturn() {
        switch selection {
        case .page, .meeting: break
        default: pageReturn = selection
        }
    }

    /// Opens a meeting, at a moment of it when there is one.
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

    /// Records now, and says why when it cannot.
    func startRecording(_ source: RecordingSource, title: String = "", botId: String? = nil, app call: DetectedCall? = nil) async -> Bool {
        let language = store?.meetings.setup?.settings.language ?? ""
        let job = await recordings.start(source, title: title, botId: botId, language: language.isEmpty ? nil : language, app: call)
        if job != nil { Haptics.success() }
        return job != nil
    }

    /// Notes of a call that was found on this Mac. No title: the server takes it
    /// from the calendar or from what is said, and never replaces one that is given.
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

/// Keeps the recorder and the setup in step while the app is open.
private struct MeetingUpkeep: ViewModifier {
    var app: AppModel
    var store: AcornStore

    func body(content: Content) -> some View {
        content
            .task(id: store.account.id) {
                await store.meetings.load()
                await store.meetings.loadSetup()
            }
            // The user's switch, also when the recorder comes later.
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
/// Some minutes of life in the background while a recording is sent.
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
