import AcornKit
import SwiftUI

// Face ID, Touch ID or the code of the device before a high-risk request is
// allowed here. A setting of this device: other devices and the server do
// not know it. A no never asks.

extension AppLock {
    /// Turning it off needs the owner, else it would protect nothing.
    public func setConfirmsRisky(_ on: Bool) async throws(ChangeError) {
        guard on != settings.confirmsRisky, !isAsking else { return }
        guard kind != .none || !on else { throw .noPasscode }
        switch await ask(on ? String(localized: "Ask before high-risk requests are allowed") : String(localized: "Stop asking before high-risk requests are allowed")) {
        case .passed: break
        // Without a code nobody could ever answer.
        case .unavailable: if on { throw .noPasscode }
        case .cancelled, .failed: throw .notConfirmed
        }
        change { $0.confirmsRisky = on }
    }

    /// Throws unless the owner of the device said yes.
    public func confirmRisky(_ count: Int) async throws {
        guard settings.confirmsRisky else { return }
        let cancelled = AcornError(code: "cancelled", message: String(localized: "Not allowed: Acorn could not check that it is you."))
        guard !isAsking else { throw cancelled }
        switch await ask(count == 1 ? String(localized: "Allow a high-risk request") : String(localized: "Allow \(count) high-risk requests")) {
        case .passed: return
        case .cancelled: throw cancelled
        case .failed(let why): throw AcornError(code: "owner_not_confirmed", message: why, hint: String(localized: "Nothing was allowed."))
        case .unavailable:
            throw AcornError(code: "owner_not_confirmed", message: String(localized: "This \(AuthKind.device) has no \(AuthKind.code.insideSentence), so Acorn can't check that it is you."),
                             hint: String(localized: "Set one up, or turn off the question in Settings › Approvals."))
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
            SettingsGroup(String(localized: "On this \(AuthKind.device)"), footer: String(localized: "Before you allow a request of high risk here, or something the safety check stopped. Deny never asks. Your other devices have their own setting.")) {
                SettingsRow(icon: kind.symbol, iconTint: AcornColor.moss, title: Self.title(kind),
                            subtitle: kind == .none ? String(localized: "First set up a \(AuthKind.code.insideSentence) for this \(AuthKind.device).") : nil) {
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
    static let mark: LocalizedStringResource = "Ask who you are for high-risk requests"

    static func title(_ kind: AuthKind) -> String {
        switch kind {
        case .passcode, .none: String(localized: "Ask for your \(AuthKind.code.insideSentence) for high-risk requests")
        default: String(localized: "Ask for \(kind.title) for high-risk requests")
        }
    }

    private func set(_ on: Bool, _ lock: AppLock) {
        busy = true
        problem = nil
        Task {
            do throws(AppLock.ChangeError) { try await lock.setConfirmsRisky(on) } catch {
                withAnimation(Motion.standard) {
                    problem = error == .noPasscode ? String(localized: "Set up a \(AuthKind.code.insideSentence) for this \(AuthKind.device) first.") : String(localized: "Nothing changed: Acorn could not check that it is you.")
                }
            }
            busy = false
        }
    }
}
