import AcornKit
import SwiftUI

// Face ID, Touch ID or the code of the device before a high-risk request is
// allowed here. A setting of this device: other devices and the server do
// not know it. A no never asks.

extension AppLock {
    /// Turning it off needs the owner, else it would protect nothing.
    public func setConfirmsRisky(_ on: Bool) async throws(ChangeError) {
        guard on != settings.confirmsRisky, !isAsking else { return }
        try await confirmChange(on: on, on ? String(localized: "Require authentication for high-risk requests") : String(localized: "Disable authentication for high-risk requests"))
        change { $0.confirmsRisky = on }
    }

    /// Throws unless the owner of the device said yes.
    public func confirmRisky(_ count: Int) async throws {
        guard settings.confirmsRisky else { return }
        let cancelled = AcornError(code: "cancelled", message: String(localized: "Authentication failed. Request not approved."))
        guard !isAsking else { throw cancelled }
        switch await ask(count == 1 ? String(localized: "Allow a high-risk request") : String(localized: "Allow \(count) high-risk requests")) {
        case .passed: return
        case .cancelled: throw cancelled
        case .failed(let why): throw AcornError(code: "owner_not_confirmed", message: why, hint: String(localized: "Nothing was allowed."))
        case .unavailable:
            throw AcornError(code: "owner_not_confirmed", message: String(localized: "This \(AuthKind.device) has no \(AuthKind.code.insideSentence) set up."),
                             hint: String(localized: "Set one up or disable this check in Settings › Approvals."))
        }
    }
}

extension AppModel {
    var ownerCheck: OwnerCheck { { [weak self] count in try await self?.system?.lock.confirmRisky(count) } }
}

/// Settings › Approvals. Nothing in a build without the app lock.
struct RiskyApprovalSetting: View {
    @Environment(AppModel.self) private var app
    @State private var busy = false
    @State private var problem: String?

    var body: some View {
        if let lock = app.system?.lock {
            let kind = lock.kind, on = lock.settings.confirmsRisky
            SettingsGroup(String(localized: "On this \(AuthKind.device)"), footer: String(localized: "Required before approving high-risk or safety-blocked requests. Denying never asks. Set per device.")) {
                SettingsRow(icon: kind.symbol, iconTint: AcornColor.moss, title: Self.title(kind),
                            subtitle: kind == .none ? String(localized: "Set up a \(AuthKind.code.insideSentence) on this \(AuthKind.device) first.") : nil) {
                    // Changes only after the check: the switch shows what is, not what was tapped.
                    Toggle(Self.title(kind), isOn: Binding(get: { on }, set: { set($0, lock) }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .disabled(busy || (kind == .none && !on))
                        .accessibilityIdentifier("settings.approvals.owner")
                }
                .settingsMark(String(localized: Self.mark))
                if let problem { Text(problem).font(.acornCaption).foregroundStyle(AcornColor.rust).groupRow(vertical: 12).transition(.reveal) }
            }
        }
    }

    /// Search always finds it by this name.
    static let mark: LocalizedStringResource = "Require authentication for high-risk requests"

    static func title(_ kind: AuthKind) -> String {
        switch kind {
        case .passcode, .none: String(localized: "Require \(AuthKind.code.insideSentence) for high-risk requests")
        default: String(localized: "Require \(kind.title) for high-risk requests")
        }
    }

    private func set(_ on: Bool, _ lock: AppLock) {
        busy = true
        problem = nil
        Task {
            do throws(AppLock.ChangeError) { try await lock.setConfirmsRisky(on) } catch {
                withAnimation(Motion.standard) { problem = error.words }
            }
            busy = false
        }
    }
}
