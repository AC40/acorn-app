#if os(macOS)
import AcornKit
import AppKit
import Observation

/// Settings › Devices › Acorn for iPhone: what is there, the install, and what keeps it alive.
@MainActor @Observable
public final class PhoneSetup {
    public static let shared = PhoneSetup()

    public private(set) var xcode: PhoneInstaller.Xcode?
    public private(set) var teams: [AppleTeam] = []
    public private(set) var phones: [ApplePhone] = []
    public private(set) var isLooking = false
    public private(set) var step: PhoneInstaller.Step?
    public private(set) var isOpening = false
    public var error: AcornError?
    public var teamId: String?
    public var phoneId: String?
    public private(set) var installed: PhoneInstall? { didSet { save() } }

    @ObservationIgnored private let installer = PhoneInstaller()
    @ObservationIgnored private let release: AcornRelease
    @ObservationIgnored private let file: URL?
    @ObservationIgnored private var keeper: Task<Void, Never>?

    init(release: AcornRelease = .current, file: URL? = PhoneSetup.standardFile) {
        self.release = release
        self.file = file
        if let file, let data = try? Data(contentsOf: file) { installed = try? AcornJSON.decoder.decode(PhoneInstall.self, from: data) }
    }

    #if DEBUG
    /// Made-up states for pictures and tests: without a file nothing is asked and nothing is kept.
    init(xcode: PhoneInstaller.Xcode?, teams: [AppleTeam] = [], phones: [ApplePhone] = [], installed: PhoneInstall? = nil, step: PhoneInstaller.Step? = nil, error: AcornError? = nil) {
        release = .current
        file = nil
        self.xcode = xcode
        self.teams = teams
        self.phones = phones
        self.installed = installed
        self.step = step
        self.error = error
    }
    #endif

    static var standardFile: URL? {
        FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?.appendingPathComponent("Acorn/iphone.json")
    }

    private func save() {
        guard let file, let installed else { return }
        do {
            try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
            try AcornJSON.encoder.encode(installed).write(to: file, options: .atomic)
        } catch {
            // Without the record this Mac does not know which iPhone it has to sign again.
            self.error = AcornError.from(error)
        }
    }

    public var team: AppleTeam? { teams.first { $0.id == teamId } ?? teams.first { $0.id == installed?.team.id } ?? teams.first }
    public var phone: ApplePhone? { phones.first { $0.id == phoneId } ?? phones.first { $0.id == installed?.phone.id } ?? phones.first }
    public var isBusy: Bool { step != nil || isOpening }
    public var isReady: Bool {
        guard case .ready = xcode, team != nil, let phone else { return false }
        return phone.reachable && phone.developerMode
    }

    // MARK: Look

    public func look() async {
        guard file != nil, !isLooking, step == nil else { return }
        isLooking = true
        defer { isLooking = false }
        xcode = await installer.xcode()
        teams = installer.teams()
        guard case .ready = xcode else { phones = []; return }
        if let found = try? await installer.phones() { phones = found }
    }

    /// While the page is open: what the user does in Xcode or on the phone
    /// shows up by itself.
    public func watch() async {
        while !Task.isCancelled {
            await look()
            try? await Task.sleep(for: .seconds(isReady ? 15 : 5))
        }
    }

    // MARK: Install

    /// The iPhone app inside this app, or the one of the newest release.
    public func appFile() async throws -> URL {
        if let own = Bundle.main.url(forResource: "Acorn-iOS", withExtension: "ipa") { return own }
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-iphone", isDirectory: true)
        var release = release
        release.nightlies = AppUpdate.shared.nightlies
        return try await release.download("Acorn-iOS.ipa", into: folder, oldest: DeviceFacts.appVersion)
    }

    public func install() async {
        guard let team, let phone, !isBusy else { return }
        await install(on: phone, team: team, fresh: installed?.phone.id == phone.id)
    }

    @discardableResult
    private func install(on phone: ApplePhone, team: AppleTeam, fresh: Bool) async -> Bool {
        // The looks before a renewal take minutes: the user may have started one. Two would share a folder.
        guard !isBusy else { return false }
        error = nil
        step = .unpacking
        defer { step = nil }
        do {
            var done = try await installer.install(app: try await appFile(), on: phone, team: team, fresh: fresh) { s in
                Task { @MainActor in if self.step != nil { self.step = s } }
            }
            if let before = installed, before.phone.id == phone.id, before.bundleId == done.bundleId {
                done.keepsFresh = before.keepsFresh
                done.opened = before.opened
            }
            installed = done
            return true
        } catch {
            self.error = AcornError.from(error)
            return false
        }
    }

    /// Starts Acorn on the iPhone, already connected to this server.
    public func open(with store: AcornStore) async {
        guard let current = installed, !isBusy else { return }
        isOpening = true
        error = nil
        defer { isOpening = false }
        do {
            var link: URL?
            if !current.opened {
                let code = try await store.api.createPairingCode(rights: .all)
                link = DeepLink.pair(server: store.account.serverURL, code: code.code).url
            }
            try await installer.open(current, link: link)
            installed?.opened = true
        } catch { self.error = AcornError.from(error) }
    }

    public func setKeepsFresh(_ on: Bool) { installed?.keepsFresh = on }

    // MARK: Keep it alive

    /// Looks every hour. A signature of a free account ends after some days,
    /// and iOS then does not start the app; its data stays.
    public func keepFresh() {
        guard keeper == nil else { return }
        keeper = Task { [weak self] in
            try? await Task.sleep(for: .seconds(90))
            while !Task.isCancelled {
                await self?.renewIfDue()
                try? await Task.sleep(for: .seconds(3600))
            }
        }
    }

    private func renewIfDue() async {
        guard let current = installed, !isBusy, current.isDue(version: DeviceFacts.appVersion), let (phone, team) = try? await target(current) else { return }
        let done = await install(on: phone, team: team, fresh: true)
        // The page shows what is wrong when the end is near; a phone that
        // was out of reach for a moment is no news.
        if !done, current.expires.timeIntervalSinceNow > 86_400 { error = nil }
    }

    /// The user asked for the new version on the iPhone. Nil: it is there.
    func updateNow() async -> AcornError? {
        guard let current = installed, !isBusy else { return nil }
        do {
            let (phone, team) = try await target(current)
            return await install(on: phone, team: team, fresh: true) ? nil : error
        } catch { return AcornError.from(error) }
    }

    /// The iPhone that this Mac set up, when it can get an app right now.
    private func target(_ current: PhoneInstall) async throws -> (ApplePhone, AppleTeam) {
        guard case .ready = await installer.xcode(), let team = installer.teams().first(where: { $0.id == current.team.id }) else {
            throw AcornError(code: "phone_xcode", message: String(localized: "Xcode on this Mac is not ready. Settings › Devices › Acorn for iPhone shows what is missing."))
        }
        guard let phone = try await installer.phones().first(where: { $0.id == current.phone.id }), phone.reachable else {
            throw AcornError(code: "phone_away", message: String(localized: "\(current.phone.name) cannot be reached. Unlock it, and connect it by cable or to the same Wi-Fi."))
        }
        return (phone, team)
    }
}
#endif
