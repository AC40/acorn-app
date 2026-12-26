import AcornKit
import SwiftUI

/// The app lock: whether Acorn is locked now, and the settings.
///
/// It locks by time since Acorn was left (`AppLockPolicy`). The mark is in
/// the shared folder, so the share sheet and Siri follow the same clock.
@MainActor
@Observable
public final class AppLock {
    /// The content is covered until the user unlocks.
    public private(set) var isLocked = false
    /// Covered because the app is not in front (the app switcher shows it), but not locked.
    public private(set) var isCovered = false
    public private(set) var settings: AppLockSettings
    public private(set) var isAsking = false
    /// Why the last try did not work.
    public private(set) var problem: String?
    /// Said once after the lock turned itself off.
    public var turnedOffNotice = false

    /// Hides names and text outside the app.
    public var hidesOutside: Bool { settings.hidesOutside }

    @ObservationIgnored let space: SharedSpace
    @ObservationIgnored let authenticator: any Authenticator
    /// The settings changed, or it locked or unlocked.
    @ObservationIgnored var onChange: [() -> Void] = []
    /// Acorn is the app in front.
    @ObservationIgnored private var isInFront = true
    /// Left during the system's question. Its dialog takes the front itself
    /// on the Mac, so this counts only when Acorn does not come back.
    @ObservationIgnored private var leftWhileAsking = false
    /// The user closed the question: do not ask again by itself.
    @ObservationIgnored private var saidNo = false
    @ObservationIgnored private var timer: Task<Void, Never>?
    @ObservationIgnored private var beat: Task<Void, Never>?
    @ObservationIgnored private var waiters: [UUID: CheckedContinuation<Bool, Never>] = [:]

    public init(space: SharedSpace = .current, authenticator: any Authenticator = DeviceAuthenticator()) {
        self.space = space
        self.authenticator = authenticator
        settings = space.settings.lock
        isLocked = AppLockPolicy.needsUnlock(settings, mark: space.read(.lastSeen), appIsStarting: true)
        if settings.isOn, !isLocked { cameToFront() }
    }

    public var kind: AuthKind { authenticator.kind() }

    // MARK: In front or not

    /// The app is still on screen but no longer in use: the app switcher, a
    /// call, Control Center.
    public func resigned() {
        guard !isAsking, settings.isOn else { return }
        if settings.hidesContent { isCovered = true }
    }

    /// Another app is in front, or the screen is off.
    public func left() {
        guard !isAsking else {
            leftWhileAsking = true
            return
        }
        // The screen that goes off while another app is in front starts no
        // new delay: it counts from when Acorn was left.
        guard isInFront else { return }
        isInFront = false
        beat?.cancel()
        guard settings.isOn else { return }
        if settings.hidesContent { isCovered = coversWhenLeft }
        guard !isLocked else { return }
        space.markSeen(left: true)
        lock(after: Double(settings.delay.rawValue))
    }

    /// Acorn is in front again.
    public func returned() {
        leftWhileAsking = false
        guard !isAsking else { return }
        let wasAway = !isInFront
        isInFront = true
        isCovered = false
        guard settings.isOn else { return }
        if isLocked {
            if wasAway { saidNo = false }
            return
        }
        timer?.cancel()
        if AppLockPolicy.needsUnlock(settings, mark: space.read(.lastSeen)) { lock() } else { cameToFront() }
    }

    func ask(_ reason: String) async -> AuthResult {
        isAsking = true
        leftWhileAsking = false
        let result = await authenticator.ask(reason: reason)
        isAsking = false
        if leftWhileAsking {
            Task { [weak self] in
                try? await Task.sleep(for: .seconds(1))
                guard let self, self.leftWhileAsking, !self.isAsking else { return }
                self.leftWhileAsking = false
                self.left()
            }
        }
        return result
    }

    /// On the Mac the window stays beside the other apps: there it is only
    /// covered when it locks.
    private var coversWhenLeft: Bool {
        #if os(macOS)
        false
        #else
        true
        #endif
    }

    private func cameToFront() {
        space.markSeen(left: false)
        beat?.cancel()
        guard settings.isOn else { return }
        beat = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(AppLockPolicy.beat))
                guard !Task.isCancelled, let self, self.isInFront, !self.isLocked else { return }
                self.space.markSeen(left: false)
            }
        }
    }

    private func lock(after seconds: Double) {
        timer?.cancel()
        guard seconds > 0 else { return lock() }
        timer = Task { [weak self] in
            try? await Task.sleep(for: .seconds(seconds))
            guard !Task.isCancelled, let self, !self.isInFront, !self.isLocked else { return }
            self.lock()
        }
    }

    private func lock() {
        timer?.cancel()
        beat?.cancel()
        isLocked = true
        saidNo = false
        problem = nil
        changed()
    }

    /// ⇧⌘L and the menu.
    public func lockNow() {
        guard settings.isOn, !isLocked else { return }
        // The other processes must lock too.
        space.remove(.lastSeen)
        lock()
        saidNo = true // the user just locked it: no question at once
    }

    // MARK: Unlock

    /// Asks when the lock screen comes up, but not again after "Cancel".
    public func unlockIfWanted() async {
        guard isLocked, isInFront, !saidNo else { return }
        await unlock()
    }

    public func unlock() async {
        guard isLocked, !isAsking else { return }
        problem = nil
        let result = await ask(String(localized: "Unlock Acorn"))
        switch result {
        case .passed: opened()
        case .cancelled: saidNo = true
        case .failed(let why):
            saidNo = true
            problem = why
        case .unavailable:
            // Without a code on the device nobody could ever unlock it. (Only
            // someone who knew the code can have taken it away.)
            change { $0.isOn = false }
            turnedOffNotice = true
            opened()
        }
    }

    private func opened() {
        isLocked = false
        isCovered = false
        saidNo = false
        if isInFront { cameToFront() } else {
            // Unlocked from the menu bar: Acorn itself is not in front.
            space.markSeen(left: true)
            lock(after: max(60, Double(settings.delay.rawValue)))
        }
        for w in waiters.values { w.resume(returning: true) }
        waiters = [:]
        changed()
    }

    /// For Siri and Shortcuts: waits until the user unlocked Acorn. False
    /// when they did not within `limit`.
    public func waitUntilUnlocked(limit: Duration = .seconds(60)) async -> Bool {
        guard isLocked else { return true }
        let id = UUID()
        Task { [weak self] in
            try? await Task.sleep(for: limit)
            self?.waiters.removeValue(forKey: id)?.resume(returning: false)
        }
        return await withCheckedContinuation { waiters[id] = $0 }
    }

    // MARK: Settings

    public enum ChangeError: Error, Hashable {
        case noPasscode, notConfirmed

        @MainActor var words: String {
            switch self {
            case .noPasscode: String(localized: "Set up a \(AuthKind.code.insideSentence) for this \(AuthKind.device) first.")
            case .notConfirmed: String(localized: "Nothing changed: Acorn could not check that it is you.")
            }
        }
    }

    /// Lets only the owner turn a protection on or off.
    func confirmChange(on: Bool, _ reason: String) async throws(ChangeError) {
        guard kind != .none || !on else { throw .noPasscode }
        switch await ask(reason) {
        case .passed: break
        // Without a code nobody could ever answer: what is on can only be turned off.
        case .unavailable: if on { throw .noPasscode }
        case .cancelled, .failed: throw .notConfirmed
        }
    }

    /// Turning it on or off needs the owner: else anyone with the open phone
    /// could lock its owner out, or open it for later.
    public func setOn(_ on: Bool) async throws(ChangeError) {
        guard on != settings.isOn, !isAsking else { return }
        try await confirmChange(on: on, on ? String(localized: "Turn on the app lock") : String(localized: "Turn off the app lock"))
        change { $0.isOn = on }
        if on { cameToFront() } else {
            timer?.cancel()
            beat?.cancel()
            isCovered = false
        }
    }

    public func setDelay(_ d: AppLockDelay) { change { $0.delay = d } }

    /// Showing content again needs the owner too.
    public func setHidesContent(_ hides: Bool) async throws(ChangeError) {
        guard hides != settings.hidesContent, !isAsking else { return }
        if settings.isOn, !hides {
            guard await ask(String(localized: "Show Acorn's content outside the app")) == .passed else { throw .notConfirmed }
        }
        change { $0.hidesContent = hides }
    }

    func change(_ edit: (inout AppLockSettings) -> Void) {
        edit(&settings)
        var all = space.settings
        all.lock = settings
        space.write(all, to: .settings)
        changed()
    }

    private func changed() { for f in onChange { f() } }

    /// For the share sheet, which stands beside Acorn: Acorn itself may have
    /// been locked or unlocked since this lock was made.
    func followSharedLock() { isLocked = space.isLocked }

    #if DEBUG
    /// For pictures.
    func show(locked: Bool, problem: String? = nil) {
        isLocked = locked
        saidNo = true
        self.problem = problem
    }
    #endif
}
