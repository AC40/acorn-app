import AcornKit
import Foundation
import Observation

/// What there is to update, in the order in which it happens: the server
/// first, so that it is never older than the apps, then this Mac, then the
/// iPhone that gets its app from this Mac.
struct UpdateOffer: Equatable {
    struct Server: Equatable {
        var from: String
        var to: String
        /// The app can start it. If not, `command` does it on the server.
        var can: Bool
        var reason: String?
        var command: String?
        var busy: [String] = []
    }
    struct App: Equatable { var from: String, to: String }
    /// The iPhone that this Mac set up.
    struct Linked: Equatable { var name: String, from: String, to: String }
    var server: Server?
    var mac: App?
    /// This iPhone, when the app runs on one.
    var phone: App?
    var linked: Linked?

    /// The iPhone app is updated by the Mac within hours. It says something only
    /// when that did not happen.
    static let phoneWaits: TimeInterval = 86_400

    /// - latest: the newest version this device found, and since when it knows it.
    /// - linked: the iPhone of this Mac, and the version it has.
    static func make(status: ServerUpdate?, latest: String?, since: Date?, app: String, isMac: Bool, linked: (name: String, version: String)? = nil, now: Date = .now) -> UpdateOffer? {
        var offer = UpdateOffer()
        // A server that its host updates, or a development build: nothing to do for the user.
        if let status, status.can || status.command != nil, let new = status.offered(deviceFound: latest) {
            offer.server = Server(from: status.version, to: new, can: status.can, reason: status.reason, command: status.command, busy: status.busy)
        }
        if let latest, AcornRelease.isNewer(latest, than: app) {
            if isMac { offer.mac = App(from: app, to: latest) } else if since.map({ now.timeIntervalSince($0) > phoneWaits }) == true { offer.phone = App(from: app, to: latest) }
        }
        let next = offer.mac?.to ?? app
        if isMac, let linked, AcornRelease.isNewer(next, than: linked.version) { offer.linked = Linked(name: linked.name, from: linked.version, to: next) }
        return offer.count > 0 ? offer : nil
    }

    private var versions: [String] { [server?.to, mac?.to, phone?.to, linked?.to].compactMap(\.self) }
    var count: Int { versions.count }
    /// The newest of them.
    var version: String { versions.max { AcornRelease.isNewer($1, than: $0) } ?? "" }

    /// The app itself can do at least a part of it.
    var canStart: Bool { server?.can == true || mac != nil || linked != nil }
    /// An app must not be newer than its server when that can be helped.
    var macWaits: Bool { server?.can == true }
}

/// The notice that a new version is there, and the update of everything with
/// one button. The sidebar of the Mac and the list of bots on the iPhone show it.
@MainActor @Observable
final class UpdateNotice {
    #if os(macOS)
    static let shared = UpdateNotice(linked: { PhoneSetup.shared.installed.map { ($0.phone.name, $0.version) } }, installPhone: { await PhoneSetup.shared.updateNow() })
    #else
    static let shared = UpdateNotice()
    #endif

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
        /// The iPhone of this Mac gets its new app.
        case phone
        /// The server made another choice about nightly versions than this Mac.
        case question(Bool)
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
    /// The iPhone that this Mac set up, and how it gets the new app.
    @ObservationIgnored private let linked: @MainActor () -> (name: String, version: String)?
    @ObservationIgnored private let installPhone: @MainActor () async -> AcornError?
    private var isUpdatingPhone = false
    /// Something on this Mac that a new start would end.
    @ObservationIgnored var isBusyHere: @MainActor () -> Bool = { false }

    static let dismissedKey = "update.dismissed"

    init(found: AppUpdate = .shared, defaults: UserDefaults = .standard, appVersion: String = DeviceFacts.appVersion, isMac: Bool = UpdateNotice.onMac,
         second: Duration = .seconds(1), status: ServerUpdate? = nil, installMac: (@MainActor () async -> AcornError?)? = nil,
         linked: @escaping @MainActor () -> (name: String, version: String)? = { nil }, installPhone: @escaping @MainActor () async -> AcornError? = { nil }) {
        self.found = found
        self.defaults = defaults
        self.appVersion = appVersion
        self.isMac = isMac
        self.second = second
        self.status = status
        self.linked = linked
        self.installPhone = installPhone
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
        .make(status: status, latest: found.latest, since: found.since, app: appVersion, isMac: isMac, linked: linked())
    }

    /// Whether this Mac follows the server to nightly versions, or back.
    var question: Bool? { found.question }

    func answer(follow: Bool) async { await found.answer(follow: follow) }

    /// Nil: nothing to say.
    var stage: Stage? {
        if let countdown { return .restarting(countdown) }
        #if os(macOS)
        if found.isWaiting { return .macWaits }
        #endif
        if found.isInstalling { return .mac }
        if isUpdatingPhone { return .phone }
        if let problem { return .failed(problem.message) }
        switch status?.state {
        case .running: return .server(to: status?.to ?? "", step: status?.step, away: isAway)
        case .waiting: return .waiting(status?.busy ?? [])
        case .failed where offer?.server != nil && offer?.version != dismissed: return .failed(status?.message ?? "")
        default: break
        }
        if let offer, offer.version != dismissed { return .offer(offer) }
        return question.map { .question($0) }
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
            var new = try await store.api.serverUpdate()
            // With another choice than the server, this device does not find what
            // the server would install. So the server looks itself.
            if new.nightlies != found.nightlies, new.can || new.command != nil, new.state == .idle, new.checkedAt.map({ Date.now.timeIntervalSince($0) > 3_600 }) ?? true,
               let looked = try? await store.api.lookForServerUpdate() { new = looked }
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

    /// One of them, or all in their order.
    enum Part { case all, server, mac, phone }

    /// The server, then this Mac. `whenIdle`: the server waits for its bots. Then the
    /// Mac app does not follow by itself: the user is somewhere else by that time.
    /// The iPhone follows after the new start of the Mac app, or at once when that is new.
    func update(_ part: Part = .all, whenIdle: Bool = false) async {
        guard !isAsking, countdown == nil, !found.isInstalling, !isUpdatingPhone else { return }
        isAsking = true
        problem = nil
        defer { isAsking = false }
        // The new Mac app can be known before the server answered: the server still goes first.
        if status == nil { await read() }
        guard let offer else { return }
        guard part != .mac, part != .phone, offer.server?.can == true, let store else {
            switch part {
            case .server: break
            case .phone: await startPhone()
            // The server goes first, also when somebody asks only for the Mac.
            case .mac: if offer.mac != nil, !offer.macWaits { await startMac() }
            case .all: if offer.mac != nil { await startMac() } else if offer.linked != nil { await startPhone() }
            }
            return
        }
        do {
            let new = try await store.api.updateServer(whenIdle: whenIdle)
            macFollows = part == .all && offer.mac != nil && new.state == .running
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

    private func startPhone() async {
        isUpdatingPhone = true
        defer { isUpdatingPhone = false }
        problem = await installPhone()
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
