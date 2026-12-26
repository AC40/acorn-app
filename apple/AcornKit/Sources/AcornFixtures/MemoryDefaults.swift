import Foundation

/// Settings that live as long as the object. A suite with a name of its own
/// leaves a file in ~/Library/Preferences: the system writes it later, even
/// when the test removed the suite at its end.
public nonisolated final class MemoryDefaults: UserDefaults, @unchecked Sendable {
    private let lock = NSLock()
    private var values: [String: Any] = [:]

    public override func object(forKey key: String) -> Any? { lock.withLock { values[key] } }
    public override func string(forKey key: String) -> String? { object(forKey: key) as? String }
    public override func bool(forKey key: String) -> Bool { object(forKey: key) as? Bool ?? false }
    public override func dictionary(forKey key: String) -> [String: Any]? { object(forKey: key) as? [String: Any] }
    public override func set(_ value: Any?, forKey key: String) { lock.withLock { values[key] = value } }
    public override func set(_ value: Bool, forKey key: String) { set(value as Any?, forKey: key) }
    public override func removeObject(forKey key: String) { set(nil as Any?, forKey: key) }
}
