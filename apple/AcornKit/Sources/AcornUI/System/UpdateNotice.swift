import AcornKit
import Foundation
import Observation

/// What there is to update, in the order in which it happens: the server
/// first, so that it is never older than the apps, then this Mac. The iPhone
/// app comes from the Mac.
struct UpdateOffer: Equatable {
    struct Server: Equatable {
        var from: String
        /// The app can start it. If not, `command` does it on the server.
        var can: Bool
        var reason: String?
        var command: String?
        var busy: [String] = []
    }
    var version: String
    var server: Server?
    /// The version of this Mac app, when it is older.
    var mac: String?
    /// The version of this iPhone app, when it is older.
    var phone: String?

    /// The iPhone app is updated by the Mac within hours. It says something only
    /// when that did not happen.
    static let phoneWaits: TimeInterval = 86_400

    /// - latest: the newest version this device found, and since when it knows it.
    static func make(status: ServerUpdate?, latest: String?, since: Date?, app: String, isMac: Bool, now: Date = .now) -> UpdateOffer? {
        var server: Server?, versions: [String] = []
        // A server that its host updates, or a development build: nothing to do for the user.
        if let status, status.can || status.command != nil, let new = status.offered(deviceFound: latest) {
            server = Server(from: status.version, can: status.can, reason: status.reason, command: status.command, busy: status.busy)
            versions.append(new)
        }
        let isOld = latest.map { AcornRelease.isNewer($0, than: app) } ?? false
        let waited = since.map { now.timeIntervalSince($0) > phoneWaits } ?? false
        let shows = isOld && (isMac || waited)
        if shows, let latest { versions.append(latest) }
        guard let version = versions.max(by: { AcornRelease.isNewer($1, than: $0) }) else { return nil }
        return UpdateOffer(version: version, server: server, mac: shows && isMac ? app : nil, phone: shows && !isMac ? app : nil)
    }

    /// The app itself can do at least a part of it.
    var canStart: Bool { server?.can == true || mac != nil }
}

/// The notice that a new version is there, and the update of everything with
/// one button. The sidebar of the Mac and the list of bots on the iPhone show it.
@MainActor @Observable
final class UpdateNotice {
    static let shared = UpdateNotice()

    enum Stage: Equatable {
        case offer(UpdateOffer)
        /// The server waits until its bots are done.
        case waiting([String])
        /// `away`: it does not answer, because it starts again.
        case server(to: String, step: String?, away: Bool)
        /// The server is done, and this app starts again in some seconds.
        case restarting(Int)
        case mac
        /// The new Mac app is ready: a dialog or a recording holds this one.
        case macWaits
        case failed(String)
    }

    private(set) var status: ServerUpdate?
    private var isAway = false
    private var countdown: Int?
    private var problem: AcornError?
    private(set) var isAsking = false
    /// The version the user does not want to hear about.
    private var dismissed: String?

    /// The user pressed "Update Now": the Mac app follows when the server is done.
    @ObservationIgnored private var macFollows = false
    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private var nap: Task<Void, Never>?
    @ObservationIgnored private var restart: Task<Void, Never>?
    @ObservationIgnored private let found: AppUpdate
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let appVersion: String
    @ObservationIgnored private let isMac: Bool
    @ObservationIgnored private let second: Duration
    @ObservationIgnored private let installMac: @MainActor () async -> AcornError?
    /// Something on this Mac that a new start would end.
    @ObservationIgnored var isBusyHere: @MainActor () -> Bool = { false }

    static let dismissedKey = "update.dismissed"

    init(found: AppUpdate = .shared, defaults: UserDefaults = .standard, appVersion: String = DeviceFacts.appVersion, isMac: Bool = UpdateNotice.onMac,
         second: Duration = .seconds(1), status: ServerUpdate? = nil, installMac: (@MainActor () async -> AcornError?)? = nil) {
        self.found = found
        self.defaults = defaults
        self.appVersion = appVersion
        self.isMac = isMac
        self.second = second
        self.status = status
        self.installMac = installMac ?? {
            #if os(macOS)
            await found.install()
            #endif
            return found.error
        }
        dismissed = defaults.string(forKey: Self.dismissedKey)
    }

    #if os(macOS)
    nonisolated static let onMac = true
    #else
    nonisolated static let onMac = false
    #endif

    // MARK: What shows

    var offer: UpdateOffer? {
        .make(status: status, latest: found.latest, since: found.since, app: appVersion, isMac: isMac)
    }

    /// Nil: nothing to say.
    var stage: Stage? {
        if let countdown { return .restarting(countdown) }
        #if os(macOS)
        if found.isWaiting { return .macWaits }
        #endif
        if found.isInstalling { return .mac }
        if let problem { return .failed(problem.message) }
        switch status?.state {
        case .running: return .server(to: status?.to ?? "", step: status?.step, away: isAway)
        case .waiting: return .waiting(status?.busy ?? [])
        case .failed where offer?.server != nil && offer?.version != dismissed: return .failed(status?.message ?? "")
        default: break
        }
        guard let offer, offer.version != dismissed else { return nil }
        return .offer(offer)
    }

    // MARK: Look

    /// Follows the server while its page is on the screen. Only a device that
    /// may set up the server hears about its updates.
    func watch(_ store: AcornStore) async {
        if self.store !== store {
            self.store = store
            (status, isAway, problem, macFollows) = (nil, false, nil, false)
        }
        while !Task.isCancelled {
            await read()
            let pause: Duration = switch status?.state {
            case .running: second * 1.5
            case .waiting: second * 10
            default: second * 1800
            }
            let nap = Task { _ = try? await Task.sleep(for: pause) }
            self.nap = nap
            await withTaskCancellationHandler { await nap.value } onCancel: { nap.cancel() }
        }
    }

    /// How many updates were started here. An answer to a question from before is old.
    @ObservationIgnored private var starts = 0

    func read() async {
        guard let store, store.maySetUp, !Demo.isOn else { return }
        do {
            let before = status?.state, asked = starts
            let new = try await store.api.serverUpdate()
            guard self.store === store, asked == starts else { return }
            (status, isAway) = (new, false)
            guard before == .running, new.state != .running else { return }
            if new.state != .failed {
                await store.refreshAll()
                followOnMac()
            }
            macFollows = false
        } catch {
            // Offline, or a server without this: the notice has nothing to say about it.
            if status?.state == .running { isAway = true }
        }
    }

    // MARK: Do

    /// The server, then this Mac. `whenIdle`: the server waits for its bots. Then the
    /// Mac app does not follow by itself: the user is somewhere else by that time.
    func update(whenIdle: Bool = false) async {
        guard !isAsking, countdown == nil, !found.isInstalling else { return }
        isAsking = true
        problem = nil
        defer { isAsking = false }
        // The new Mac app can be known before the server answered: the server still goes first.
        if status == nil { await read() }
        guard let offer else { return }
        guard offer.server?.can == true, let store else {
            if offer.mac != nil { await startMac() }
            return
        }
        do {
            let new = try await store.api.updateServer(whenIdle: whenIdle)
            macFollows = offer.mac != nil && new.state == .running
            starts += 1
            status = new
            nap?.cancel()
        } catch { problem = AcornError.from(error) }
    }

    private func followOnMac() {
        // Only behind a server that has the new version now.
        guard macFollows, let offer, offer.mac != nil, offer.server == nil, !isBusyHere() else { return }
        restart = Task {
            for left in stride(from: 5, to: 0, by: -1) {
                countdown = left
                try? await Task.sleep(for: second)
                guard !Task.isCancelled else { return }
            }
            countdown = nil
            await startMac()
        }
    }

    /// The Mac app stays as it is for now; the notice stays, too.
    func later() {
        restart?.cancel()
        countdown = nil
    }

    private func startMac() async {
        // A recording would end with the app.
        guard !isBusyHere() else {
            problem = AcornError(code: "recording", message: String(localized: "Acorn records right now. Update when the recording is done."))
            return
        }
        problem = await installMac()
    }

    /// Takes back an update that waits.
    func cancel() async { await forget() }

    /// Not again for this version. The next one shows again.
    func dismiss() async {
        if let version = offer?.version ?? status?.to {
            dismissed = version
            defaults.set(version, forKey: Self.dismissedKey)
        }
        problem = nil
        if status?.state == .failed { await forget() }
    }

    private func forget() async {
        guard let store else { return }
        do { status = try await store.api.forgetServerUpdate() } catch { problem = AcornError.from(error) }
    }

    func setAuto(_ on: Bool) async {
        guard let store else { return }
        do { status = try await store.api.setServerAutoUpdate(on) } catch { problem = AcornError.from(error) }
    }
}
