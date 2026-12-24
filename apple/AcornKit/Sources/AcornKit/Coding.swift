import Foundation

/// Shared JSON coders for the Acorn protocol (camelCase keys, RFC 3339 dates
/// with optional fractional seconds of any length).
public enum AcornJSON {
    public static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .custom { decoder in
            let c = try decoder.singleValueContainer()
            let s = try c.decode(String.self)
            guard let date = RFC3339.parse(s) else {
                throw DecodingError.dataCorruptedError(in: c, debugDescription: "Bad RFC 3339 date: \(s)")
            }
            return date
        }
        return d
    }()

    public static let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.dateEncodingStrategy = .custom { date, encoder in
            var c = encoder.singleValueContainer()
            try c.encode(RFC3339.format(date))
        }
        e.outputFormatting = [.withoutEscapingSlashes]
        return e
    }()
}

/// RFC 3339 parsing that accepts any number of fractional digits (Go emits
/// up to nine) and any offset.
public enum RFC3339 {
    nonisolated(unsafe) private static let plain: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()

    nonisolated(unsafe) private static let fractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static let lock = NSLock()

    public static func parse(_ string: String) -> Date? {
        var s = string
        var fraction: Double = 0
        if let dot = s.firstIndex(of: ".") {
            var end = s.index(after: dot)
            while end < s.endIndex, s[end].isNumber { end = s.index(after: end) }
            let digits = s[s.index(after: dot)..<end]
            fraction = Double("0." + digits) ?? 0
            s.removeSubrange(dot..<end)
        }
        lock.lock(); defer { lock.unlock() }
        guard let base = plain.date(from: s) else { return nil }
        return base.addingTimeInterval(fraction)
    }

    public static func format(_ date: Date) -> String {
        lock.lock(); defer { lock.unlock() }
        return fractional.string(from: date)
    }
}

// MARK: - Lenient decoding

/// A type with a natural default, used when a field is missing or null.
public protocol HasDefaultValue {
    static var defaultValue: Self { get }
}

extension Array: HasDefaultValue { public static var defaultValue: Self { [] } }
extension Dictionary: HasDefaultValue { public static var defaultValue: Self { [:] } }
extension String: HasDefaultValue { public static var defaultValue: Self { "" } }
extension Bool: HasDefaultValue { public static var defaultValue: Self { false } }
extension Int: HasDefaultValue { public static var defaultValue: Self { 0 } }
extension Double: HasDefaultValue { public static var defaultValue: Self { 0 } }

/// Decodes a missing or null field as the type's default value instead of
/// failing the whole object. Keeps the client usable when the server omits
/// an optional-ish field.
@propertyWrapper
public struct Lenient<Value: Codable & Hashable & Sendable & HasDefaultValue>: Codable, Hashable, Sendable {
    public var wrappedValue: Value
    public init(wrappedValue: Value) { self.wrappedValue = wrappedValue }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { wrappedValue = .defaultValue; return }
        wrappedValue = (try? c.decode(Value.self)) ?? .defaultValue
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(wrappedValue)
    }
}

extension KeyedDecodingContainer {
    public func decode<V>(_ type: Lenient<V>.Type, forKey key: Key) throws -> Lenient<V> {
        (try? decodeIfPresent(type, forKey: key)) ?? Lenient(wrappedValue: .defaultValue)
    }
}

/// A string enum that decodes unknown values to a fallback case instead of
/// failing, so newer servers do not break older clients.
public protocol OpenEnum: RawRepresentable, Codable, Hashable, Sendable, HasDefaultValue where RawValue == String {
    static var unknownValue: Self { get }
}

extension OpenEnum {
    public init(from decoder: any Decoder) throws {
        let c = try decoder.singleValueContainer()
        let raw = (try? c.decode(String.self)) ?? ""
        self = Self(rawValue: raw) ?? Self.unknownValue
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }

    public static var defaultValue: Self { unknownValue }
}
