import AcornKit
import SwiftUI

/// Over everything while Acorn is locked. No names, no numbers.
public struct AppLockScreen: View {
    var lock: AppLock
    /// Only a cover for the app switcher: no button.
    var isCover: Bool
    /// In the menu bar's small window.
    var isSmall: Bool

    /// In the share sheet, which starts over after the unlocking and asks itself.
    var onUnlock: (() async -> Void)?

    public init(lock: AppLock, isCover: Bool = false, isSmall: Bool = false, onUnlock: (() async -> Void)? = nil) {
        self.lock = lock
        self.onUnlock = onUnlock
        self.isCover = isCover
        self.isSmall = isSmall
    }

    public var body: some View {
        ZStack {
            AcornColor.canvas.ignoresSafeArea()
            if AcornTheme.current.isTranslucent {
                // The pages' colour lets the desktop through. The lock must not.
                Rectangle().fill(AcornTheme.quietPage).ignoresSafeArea()
            }
            ViewThatFits(in: .vertical) {
                content
                ScrollView { content.frame(maxWidth: .infinity) }
            }
        }
        #if os(macOS)
        // It lies over the title bar: the window can still be moved.
        .gesture(WindowDragGesture())
        #endif
        .accessibilityAddTraits(.isModal)
        .accessibilityIdentifier("lock.screen")
        // Asks as soon as it is up, as the system's own locked apps do.
        .task(id: lock.isLocked) { if !isCover, !isSmall, onUnlock == nil { await lock.unlockIfWanted() } }
    }

    private var content: some View {
        VStack(spacing: isSmall ? Space.m : Space.xl) {
            AcornMark(showsFace: false).frame(width: isSmall ? 44 : 72, height: isSmall ? 44 : 72).accessibilityHidden(true)
            if !isCover {
                VStack(spacing: Space.s) {
                    Text("Acorn is locked").font(isSmall ? .acornHeadline : .acornDisplay(24)).foregroundStyle(AcornColor.ink)
                        .accessibilityAddTraits(.isHeader)
                    if let problem = lock.problem {
                        Text(problem).font(.acornCallout).foregroundStyle(AcornColor.rust)
                            .multilineTextAlignment(.center).frame(maxWidth: 320)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Button { Task { if let onUnlock { await onUnlock() } else { await lock.unlock() } } } label: {
                    Label("Unlock with \(lock.kind.title)", systemImage: lock.kind.symbol)
                }
                .buttonStyle(.acornPrimary(small: isSmall))
                .keyboardShortcut(.defaultAction)
                .disabled(lock.isAsking)
                .accessibilityIdentifier("lock.unlock")
            }
        }
        .padding(isSmall ? Space.l : Space.xl)
        .animation(Motion.gentle(Motion.quick), value: lock.problem)
    }
}

extension AcornTheme {
    /// A solid page for the see-through theme.
    static var quietPage: Color { Color(light: .rgb(0xF4F6F9), dark: .rgb(0x17191D)) }
}

/// Settings › App Lock.
struct AppLockSettingsView: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        if let lock = app.system?.lock { AppLockSettingsForm(lock: lock) } else {
            EmptyStateView(symbol: "lock", title: "App lock", message: "This build of Acorn has no app lock.")
        }
    }
}

struct AppLockSettingsForm: View {
    var lock: AppLock
    @State private var problem: String?
    @State private var busy = false

    /// The iPhone's page has this name in its bar already.
    #if os(iOS)
    private static let title: String? = nil
    #else
    private static let title: String? = "App Lock"
    #endif

    var body: some View {
        let kind = lock.kind
        VStack(alignment: .leading, spacing: 22) {
            if lock.turnedOffNotice {
                note("Acorn turned the lock off, because this \(AuthKind.device) no longer has a \(AuthKind.code.lowercased()).", symbol: "lock.open.fill")
                    .transition(.reveal)
            }
            SettingsGroup(Self.title, footer: footer(kind)) {
                SettingsRow(title: kind == .none || kind == .passcode ? "Lock Acorn" : "Lock with \(kind.title)",
                            subtitle: kind == .none ? "First set up a \(AuthKind.code.lowercased()) for this \(AuthKind.device)." : nil) {
                    // Changes only after the check: the switch shows what is, not what was tapped.
                    Toggle("Lock Acorn", isOn: Binding(get: { lock.settings.isOn }, set: { on in run { () async throws(AppLock.ChangeError) in try await lock.setOn(on) } }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .disabled(busy || (kind == .none && !lock.settings.isOn))
                        .accessibilityIdentifier("settings.lock.on")
                }
                // Its title names what this device has; search always says "Lock Acorn".
                .settingsMark("Lock Acorn")
                if lock.settings.isOn {
                    VStack(spacing: 0) {
                        RowDivider()
                        SettingsRow(title: "Lock", subtitle: Self.delayNote) {
                            PopUpPicker("Lock", selection: Binding(get: { lock.settings.delay }, set: { lock.setDelay($0) })) {
                                ForEach(AppLockDelay.allCases) { Text($0.title).tag($0) }
                            }
                            .labelsHidden().pickerStyle(.menu).fixedSize()
                            .accessibilityIdentifier("settings.lock.delay")
                        }
                    }
                    .transition(.reveal)
                }
            }
            if lock.settings.isOn {
                SettingsGroup(footer: "Notifications then only say that a bot needs you, and they have no Allow or Deny. Widgets, the share sheet, Siri and Spotlight show no names or text until you unlock Acorn.") {
                    SettingsRow(title: "Hide content outside Acorn", subtitle: Self.hideNote) {
                        Toggle("Hide content outside Acorn", isOn: Binding(get: { lock.settings.hidesContent }, set: { on in run { () async throws(AppLock.ChangeError) in try await lock.setHidesContent(on) } }))
                            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).disabled(busy)
                            .accessibilityIdentifier("settings.lock.hide")
                    }
                }
                .transition(.reveal)
                Button { lock.lockNow() } label: { Label("Lock Now", systemImage: "lock.fill") }
                    .buttonStyle(.acornSecondary(small: true))
                    .accessibilityIdentifier("settings.lock.now")
            }
            if let problem { note(problem, symbol: "exclamationmark.circle.fill").transition(.reveal) }
        }
        .animation(Motion.gentle(Motion.standard), value: lock.settings.isOn)
        .animation(Motion.gentle(Motion.standard), value: problem)
        .onDisappear { lock.turnedOffNotice = false }
    }

    private func note(_ text: String, symbol: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Image(systemName: symbol).foregroundStyle(AcornColor.amber).accessibilityHidden(true)
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .acornCard()
    }

    private func run(_ work: @escaping () async throws(AppLock.ChangeError) -> Void) {
        busy = true
        problem = nil
        Task {
            do throws(AppLock.ChangeError) { try await work() } catch {
                switch error {
                case .noPasscode: problem = "Set up a \(AuthKind.code.lowercased()) for this \(AuthKind.device) first."
                case .notConfirmed: problem = "Nothing changed: Acorn could not check that it is you."
                }
            }
            busy = false
        }
    }

    private func footer(_ kind: AuthKind) -> String {
        switch kind {
        case .none: "Acorn uses the \(AuthKind.code.lowercased()) of this \(AuthKind.device), so it needs one."
        case .passcode: "You unlock Acorn with the \(AuthKind.code.lowercased()) of this \(AuthKind.device)."
        default: "If \(kind.title) does not work, you can use the \(AuthKind.code.lowercased()) of this \(AuthKind.device)."
        }
    }

    #if os(macOS)
    static let delayNote = "Counted from when you leave Acorn or lock the screen."
    static let hideNote = "In notifications and widgets."
    #else
    static let delayNote = "The time starts when you leave Acorn."
    static let hideNote = "In the app switcher, notifications, widgets and the Live Activity."
    #endif
}
