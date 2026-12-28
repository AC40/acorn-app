import AcornKit
import Foundation
import Observation
#if os(macOS)
import AppKit
import Security
#endif

/// Looks every hour for a new version of Acorn. The Mac app installs it itself;
/// `UpdateNotice` tells the user and updates the server first.
@MainActor @Observable
public final class AppUpdate {
    public static let shared = AppUpdate()

    public private(set) var latest: String? { didSet { if latest != oldValue { remember() } } }
    /// Since when this device knows the newest version.
    public private(set) var since: Date?
    @ObservationIgnored private var looked: Date?
    public private(set) var isLooking = false
    public private(set) var isInstalling = false
    public var error: AcornError?
    @ObservationIgnored private var release: AcornRelease
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var clock: Task<Void, Never>?

    public init(release: AcornRelease = .current, latest: String? = nil, defaults: UserDefaults = .standard) {
        self.release = release
        self.defaults = defaults
        self.release.nightlies = defaults.bool(forKey: Self.nightliesKey)
        self.latest = latest
        remember()
    }

    static let sinceKey = "update.since"

    /// Kept over a new start: "0.4.2|786000000".
    private func remember() {
        guard let latest else { return }
        let parts = UserDefaults.standard.string(forKey: Self.sinceKey)?.split(separator: "|") ?? []
        if parts.count == 2, parts[0] == latest, let at = Double(parts[1]) { since = Date(timeIntervalSinceReferenceDate: at) } else {
            since = .now
            UserDefaults.standard.set("\(latest)|\(Date.now.timeIntervalSinceReferenceDate)", forKey: Self.sinceKey)
        }
    }

    static let nightliesKey = "update.nightlies"
    /// This device takes nightly versions.
    public var nightlies: Bool { release.nightlies }

    /// The choice belongs to the server (Settings › Server), so that
    /// no app is newer than its server. This device keeps it for the next start.
    public func follow(nightlies: Bool) async {
        guard nightlies != release.nightlies else { return }
        release.nightlies = nightlies
        defaults.set(nightlies, forKey: Self.nightliesKey)
        // What was found with the other choice does not count any more.
        latest = nil
        looked = nil
        await lookIfDue()
    }

    public static let settingKey = "update.look"
    static var isOn: Bool { UserDefaults.standard.object(forKey: settingKey) as? Bool ?? true }

    /// There is a newer version than the given one.
    public func newer(than version: String) -> String? { latest.flatMap { AcornRelease.isNewer($0, than: version) ? $0 : nil } }

    public func start() {
        guard clock == nil else { return }
        clock = Task { [weak self] in
            try? await Task.sleep(for: .seconds(15))
            while !Task.isCancelled {
                await self?.lookIfDue()
                // A Mac that just woke up may not have the network yet.
                try? await Task.sleep(for: .seconds(60))
                await self?.lookIfDue()
                try? await Task.sleep(for: .seconds(Self.every))
            }
        }
    }

    /// On the iPhone the time after which a look counts as old when the app comes back.
    #if os(iOS)
    static let every: TimeInterval = 900
    #else
    static let every: TimeInterval = 3_600
    #endif

    static func isDue(looked: Date?, now: Date) -> Bool { looked.map { now.timeIntervalSince($0) >= every } ?? true }

    /// iOS stops the clock of an app that is not on the screen, so it also looks
    /// when it comes back.
    public func lookIfDue(now: Date = .now) async {
        guard Self.isOn, !Demo.isOn, Self.isDue(looked: looked, now: now) else { return }
        await look(quiet: true)
    }

    public func look(quiet: Bool = false) async {
        guard !isLooking else { return }
        isLooking = true
        defer { isLooking = false }
        if !quiet { error = nil }
        do {
            let asked = release.nightlies, new = try await release.latest()
            guard asked == release.nightlies else { return } // the choice changed on the way; the next look is due
            latest = new
            looked = .now
        } catch { if !quiet { self.error = AcornError.from(error) } }
    }

    static var waitingText: String { String(localized: "Close the open dialog or stop the recording. Acorn then starts again by itself.") }

    #if os(macOS)
    /// The new app is here and waits until this one can quit.
    public private(set) var isWaiting = false
    /// The new app is in the place of this one, which still runs.
    @ObservationIgnored private var isReplaced = false
    /// What a new start would end, or what would stop it.
    @ObservationIgnored var isBlocked: @MainActor () -> Bool = { AppRestart.isBlocked || UpdateNotice.shared.isBusyHere() }

    /// Downloads the new app, checks the signature of the release and that the
    /// same developer signed the app, puts it in the place of this one and starts it.
    public func install() async {
        guard !isInstalling else { return }
        isInstalling = true
        error = nil
        defer { isInstalling = false }
        do {
            let here = Bundle.main.bundleURL
            if !isReplaced {
                guard !here.path.contains("/AppTranslocation/"), !here.path.hasPrefix("/Volumes/"), FileManager.default.isWritableFile(atPath: here.deletingLastPathComponent().path) else {
                    throw AcornError(code: "update_place", message: String(localized: "Acorn cannot update itself in this place."), hint: String(localized: "Quit Acorn, move it into the Applications folder, and open it there."))
                }
                let folder = try FileManager.default.url(for: .itemReplacementDirectory, in: .userDomainMask, appropriateFor: here, create: true)
                defer { try? FileManager.default.removeItem(at: folder) }
                let zip = try await release.download("Acorn-mac.zip", into: folder, oldest: DeviceFacts.appVersion)
                let new = try await Self.unpack(zip, into: folder)
                try Self.checkSigner(of: new)
                // Before the change: an app that goes on without its files on the
                // disk cannot load what it needs later, nor check another update.
                try await waitUntilFree()
                _ = try FileManager.default.replaceItemAt(here, withItemAt: new)
                isReplaced = true
            }
            try await waitUntilFree()
            try AppRestart.now(here)
        } catch { self.error = AcornError.from(error) }
    }

    func waitUntilFree(look: Duration = .milliseconds(500)) async throws {
        defer { isWaiting = false }
        while isBlocked() {
            isWaiting = true
            try await Task.sleep(for: look)
        }
    }

    @concurrent private static func unpack(_ zip: URL, into folder: URL) async throws -> URL {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/bin/ditto")
        p.arguments = ["-x", "-k", zip.path, folder.appendingPathComponent("new").path]
        try p.run()
        p.waitUntilExit()
        let app = folder.appendingPathComponent("new/Acorn.app", isDirectory: true)
        guard p.terminationStatus == 0, FileManager.default.fileExists(atPath: app.path) else {
            throw AcornError(code: "bad_release", message: String(localized: "The new version could not be unpacked."), hint: String(localized: "Try again."))
        }
        return app
    }

    /// Which call of the Security framework said no, and why.
    struct SignerFault: Error, CustomStringConvertible {
        var step: String, status: OSStatus
        var detail: String?
        var description: String {
            let words = SecCopyErrorMessageString(status, nil) as String? ?? "unknown" // stays English
            return "\(step): \(status) (\(words))" + (detail.map { ", \($0)" } ?? "")
        }
    }

    /// `me`: the code of the running app.
    static func checkSigner(of app: URL, me: () -> (OSStatus, SecCode?) = { var c: SecCode?; return (SecCodeCopySelf([], &c), c) }) throws {
        let rule: SecRequirement
        do { rule = try ownRule(me) } catch {
            AppRestart.log.error("The signature of the running app cannot be read: \(String(describing: error), privacy: .public)") // stays English
            // Its files are gone when something else put a new version in its place.
            throw AcornError(code: "update_self", message: String(localized: "Acorn changed on the disk while it was open, so it cannot check the new version."), hint: String(localized: "Quit Acorn and open it again."))
        }
        do { try check(app, rule) } catch {
            AppRestart.log.error("The new version was refused: \(String(describing: error), privacy: .public)") // stays English
            throw AcornError(code: "update_signer", message: String(localized: "The new version is not signed by the maker of this one, so it was not installed."), hint: String(localized: "Download Acorn again from its website."))
        }
    }

    /// What this app asks of the signature of its next version.
    static func ownRule(_ me: () -> (OSStatus, SecCode?)) throws -> SecRequirement {
        let (status, me) = me()
        let code = try found("SecCodeCopySelf", status, me)
        var own: SecStaticCode?, rule: SecRequirement?
        let file = try found("SecCodeCopyStaticCode", SecCodeCopyStaticCode(code, [], &own), own)
        return try found("SecCodeCopyDesignatedRequirement", SecCodeCopyDesignatedRequirement(file, [], &rule), rule)
    }

    static func check(_ app: URL, _ rule: SecRequirement) throws {
        var new: SecStaticCode?, why: Unmanaged<CFError>?
        let file = try found("SecStaticCodeCreateWithPath", SecStaticCodeCreateWithPath(app as CFURL, [], &new), new)
        let status = SecStaticCodeCheckValidityWithErrors(file, SecCSFlags(rawValue: kSecCSCheckAllArchitectures | kSecCSCheckNestedCode | kSecCSStrictValidate), rule, &why)
        let error = why?.takeRetainedValue()
        guard status == errSecSuccess else { throw SignerFault(step: "SecStaticCodeCheckValidity", status: status, detail: error.map { String(describing: $0) }) }
    }

    private static func found<T>(_ step: String, _ status: OSStatus, _ value: T?) throws -> T {
        guard status == errSecSuccess, let value else { throw SignerFault(step: step, status: status) }
        return value
    }
    #endif
}
