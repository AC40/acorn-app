import Foundation

/// The demo without a server ("Look Around First"). Its address has a scheme
/// that no URL session knows, so also a request that goes around the
/// transport fails on this device.
public enum Demo {
    static let scheme = "acorn-demo"
    public static let account = ServerAccount(serverURL: URL(string: "\(scheme)://demo")!, token: "", deviceId: "demo", serverName: "Demo")
    /// While the demo is on, the app sends nothing by itself.
    @MainActor public static var isOn = false
    /// The answer to what the demo cannot do.
    public static let refusal = AcornError(code: "demo", message: String(localized: "This is only a demo."), hint: String(localized: "Set up your server to do this."), status: 409)
}

extension APIClient {
    /// For what does not go through the transport: large files.
    func needsServer() throws {
        if baseURL.scheme == Demo.scheme { throw Demo.refusal }
    }
}

extension AcornStore {
    /// Ends the demo and forgets what it kept on this device.
    public func stopDemo() {
        guard account.id == Demo.account.id else { return }
        stop()
        // Its own folder among the temporary files, or none at all.
        try? FileManager.default.removeItem(at: outbox.directory.deletingLastPathComponent())
        UserDefaults.standard.removeObject(forKey: Self.featuresKey(account.id))
    }
}
