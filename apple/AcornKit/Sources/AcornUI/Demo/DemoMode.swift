import SwiftUI

// "Look Around First": the app with made-up bots, without a server. The demo
// lives in memory. It has no account and no connection, and the parts of the
// app that reach outside (notifications, widgets, Siri, the recorder, bots on
// this Mac) never see it.

extension AppModel {
    public var isDemo: Bool { store?.account.id == Demo.account.id }

    /// The store for everything outside this window: never the demo's.
    public var realStore: AcornStore? { isDemo ? nil : store }

    /// Only for who has no server yet.
    var canLookAround: Bool { accounts.isEmpty }

    public func startDemo() {
        guard canLookAround, store == nil, let server = DemoServer() else { return }
        Demo.isOn = true
        let s = AcornStore(account: Demo.account, transport: DemoTransport(server: server))
        server.emit = { [weak s] in s?.apply($0) }
        demoRecorder = recordings.recorder
        recordings.recorder = nil
        show(demo: s)
        isOnboarding = false
        Task {
            await s.startDemo()
            // A chat says more than an inbox to somebody who looks around.
            if store === s, isWide, selection == .inbox, let bot = s.bot("pip") { selection = .bot(bot.id) }
        }
    }

    /// Ends the demo, if it is on, and goes to "Connect to your server".
    public func leaveDemo() {
        guard isDemo, let s = store else { return }
        s.stopDemo()
        forgetPlaces()
        onboarding = OnboardingModel()
        onboarding.step = .connect
        isOnboarding = true
        // The user's own, as they were before. While this is still the demo,
        // nothing is written.
        chatPrefs = .load()
        libraryPrefs = .load()
        #if os(macOS)
        UserDefaults.standard.removeObject(forKey: QuickMessage.botKey)
        #endif
        show(demo: nil)
        recordings.recorder = demoRecorder
        demoRecorder = nil
        Demo.isOn = false
    }

    /// Nothing of the demo is open or can be gone back to.
    private func forgetPlaces() {
        meetingPlayer.stop()
        selection = .inbox
        history = NavHistory()
        panel = nil
        botSettings = nil
        showsNewBot = false
        showsNewGroup = false
        showsCommandPalette = false
        routineSheet = nil
        meetingSheet = nil
        meetingTarget = nil
        snoozing = nil
        exportingChat = nil
        renamingChat = nil
        confirmingDelete = nil
        jumpTarget = nil
        filesTarget = nil
        composerQuote = nil
        composerTypeAhead = ""
        undo = nil
        pageReturn = nil
        phonePage = nil
        phoneMeeting = nil
        phonePath = []
        phoneTab = .bots
        phoneSettingsPath = []
        phoneLibraryPath = NavigationPath()
    }
}

/// The line that says this is not real, with the way out.
struct DemoBar: View {
    @Environment(AppModel.self) private var app
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        if app.root.isDemo {
            // At the largest text sizes the button is as wide as a phone.
            let tall = typeSize.isAccessibilitySize
            let row = tall ? AnyLayout(VStackLayout(alignment: .leading, spacing: Space.xs)) : AnyLayout(HStackLayout(spacing: Space.s))
            row {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: Space.s) { title; words(String(localized: "Made-up bots. Nothing leaves this device.")) }
                    HStack(spacing: Space.s) { title; words(String(localized: "Made-up bots")) }
                    title
                }
                .lineLimit(1)
                if !tall { Spacer(minLength: 0) }
                Button("Set Up Your Server") { app.root.leaveDemo() }
                    .buttonStyle(.acornSecondary(small: true)).fixedSize(horizontal: !tall, vertical: true)
                    .accessibilityIdentifier("demo.leave")
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Space.m).padding(.vertical, 6)
            .background { AcornColor.accent.opacity(0.10).background(AcornColor.canvas).ignoresSafeArea(edges: .top) }
            .overlay(alignment: .bottom) { Rectangle().fill(AcornColor.accent.opacity(0.25)).frame(height: 1) }
            .accessibilityElement(children: .contain)
        }
    }

    private var title: some View { Text("Demo").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink) }
    private func words(_ text: String) -> some View { Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
}
