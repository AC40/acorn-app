import Foundation

public enum Demo {
    static let scheme = "acorn-demo"
    public static let account = ServerAccount(serverURL: URL(string: "\(scheme)://demo")!, token: "", deviceId: "demo", serverName: "Demo")
    @MainActor public static var isOn = false
    public static let refusal = AcornError(code: "demo", message: String(localized: "This is only a demo."), hint: String(localized: "Set up your server to do this."), status: 409)
}

extension APIClient {
    func needsServer() throws {
        if baseURL.scheme == Demo.scheme { throw Demo.refusal }
    }
}

extension AcornStore {
    public func stopDemo() {
        guard account.id == Demo.account.id else { return }
        stop()
        if let folder = outbox.temporaryFolder { try? FileManager.default.removeItem(at: folder) }
        UserDefaults.standard.removeObject(forKey: Self.featuresKey(account.id))
    }
}
