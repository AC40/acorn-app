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

    /// The choice belongs to the server (Settings › Server & Devices), so that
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

    #if os(macOS)
    /// Downloads the new app, checks the signature of the release and that the
    /// same developer signed the app, puts it in the place of this one and starts it.
    public func install() async {
        guard !isInstalling else { return }
        isInstalling = true
        error = nil
        defer { isInstalling = false }
        do {
            let here = Bundle.main.bundleURL
            guard !here.path.contains("/AppTranslocation/"), !here.path.hasPrefix("/Volumes/"), FileManager.default.isWritableFile(atPath: here.deletingLastPathComponent().path) else {
                throw AcornError(code: "update_place", message: String(localized: "Acorn cannot update itself in this place."), hint: String(localized: "Quit Acorn, move it into the Applications folder, and open it there."))
            }
            let folder = try FileManager.default.url(for: .itemReplacementDirectory, in: .userDomainMask, appropriateFor: here, create: true)
            defer { try? FileManager.default.removeItem(at: folder) }
            let zip = try await release.download("Acorn-mac.zip", into: folder, oldest: DeviceFacts.appVersion)
            let new = try await Self.unpack(zip, into: folder)
            try Self.checkSigner(of: new)
            _ = try FileManager.default.replaceItemAt(here, withItemAt: new)
            Self.startAgain(here)
        } catch { self.error = AcornError.from(error) }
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

    private static func checkSigner(of app: URL) throws {
        var me: SecCode?, own: SecStaticCode?, rule: SecRequirement?, new: SecStaticCode?
        guard SecCodeCopySelf([], &me) == errSecSuccess, let me, SecCodeCopyStaticCode(me, [], &own) == errSecSuccess, let own,
              SecCodeCopyDesignatedRequirement(own, [], &rule) == errSecSuccess, let rule,
              SecStaticCodeCreateWithPath(app as CFURL, [], &new) == errSecSuccess, let new,
              SecStaticCodeCheckValidity(new, SecCSFlags(rawValue: kSecCSCheckAllArchitectures | kSecCSCheckNestedCode | kSecCSStrictValidate), rule) == errSecSuccess else {
            throw AcornError(code: "update_signer", message: String(localized: "The new version is not signed by the maker of this one, so it was not installed."), hint: String(localized: "Download Acorn again from its website."))
        }
    }

    private static func startAgain(_ app: URL) {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", "while kill -0 \"$1\" 2>/dev/null; do sleep 0.2; done; exec /usr/bin/open \"$2\"", "sh", String(ProcessInfo.processInfo.processIdentifier), app.path]
        try? p.run()
        NSApp.terminate(nil)
    }
    #endif
}
