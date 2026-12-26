import Foundation
import os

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
/// up to nine) and any offset. A page of a thread has hundreds of dates, so
/// the usual form is read and written here digit by digit; the system's
/// formatter, about 30 times slower, does what is left.
public enum RFC3339 {
    public static func parse(_ string: String) -> Date? {
        var string = string
        return string.withUTF8 { quick($0) } ?? slow(string)
    }

    /// Milliseconds, in UTC: "2026-12-18T09:00:00.000Z".
    public static func format(_ date: Date) -> String {
        let ms = (date.timeIntervalSince1970 * 1000).rounded()
        // The years 1 to 9999.
        guard ms >= -62_135_596_800_000, ms < 253_402_300_800_000 else {
            lock.lock(); defer { lock.unlock() }
            return fractional.string(from: date)
        }
        let total = Int(ms)
        let day = Int((Double(total) / 86_400_000).rounded(.down)), rest = total - day * 86_400_000
        let (y, m, d) = civil(day)
        return String(unsafeUninitializedCapacity: 24) { out in
            func put(_ n: Int, _ digits: Int, at i: Int, then mark: UInt8) {
                var n = n
                for j in stride(from: i + digits - 1, through: i, by: -1) {
                    out[j] = UInt8(48 + n % 10)
                    n /= 10
                }
                out[i + digits] = mark
            }
            put(y, 4, at: 0, then: UInt8(ascii: "-"))
            put(m, 2, at: 5, then: UInt8(ascii: "-"))
            put(d, 2, at: 8, then: UInt8(ascii: "T"))
            put(rest / 3_600_000, 2, at: 11, then: UInt8(ascii: ":"))
            put(rest / 60_000 % 60, 2, at: 14, then: UInt8(ascii: ":"))
            put(rest / 1000 % 60, 2, at: 17, then: UInt8(ascii: "."))
            put(rest % 1000, 3, at: 20, then: UInt8(ascii: "Z"))
            return 24
        }
    }

    // MARK: The usual form

    /// "2026-12-18T09:00:00", maybe a fraction, then "Z" or "+01:00". nil for all else.
    private static func quick(_ s: UnsafeBufferPointer<UInt8>) -> Date? {
        guard s.count >= 20, s[4] == UInt8(ascii: "-"), s[7] == UInt8(ascii: "-"), s[10] == UInt8(ascii: "T"), s[13] == UInt8(ascii: ":"), s[16] == UInt8(ascii: ":") else { return nil }
        func number(_ range: Range<Int>) -> Int? {
            var n = 0
            for i in range {
                guard s[i] >= 48, s[i] <= 57 else { return nil }
                n = n * 10 + Int(s[i] - 48)
            }
            return n
        }
        guard let y = number(0..<4), let m = number(5..<7), let d = number(8..<10), let h = number(11..<13), let min = number(14..<16), let sec = number(17..<19),
              y >= 1600, (1...12).contains(m), (1...31).contains(d), h < 24, min < 60, sec < 60 else { return nil }
        let day = days(y, m, d)
        // A day the month does not have.
        guard civil(day) == (y, m, d) else { return nil }
        var i = 19, fraction = 0.0
        if s[i] == UInt8(ascii: ".") {
            var digits = 0.0, scale = 1.0
            i += 1
            while i < s.count, s[i] >= 48, s[i] <= 57 {
                if scale < 1e15 {
                    digits = digits * 10 + Double(s[i] - 48)
                    scale *= 10
                }
                i += 1
            }
            guard scale > 1 else { return nil }
            fraction = digits / scale
        }
        guard i < s.count else { return nil }
        var offset = 0
        if s[i] == UInt8(ascii: "Z") {
            guard i + 1 == s.count else { return nil }
        } else {
            guard i + 6 == s.count, s[i + 3] == UInt8(ascii: ":"), s[i] == UInt8(ascii: "+") || s[i] == UInt8(ascii: "-"),
                  let oh = number(i + 1..<i + 3), let om = number(i + 4..<i + 6), oh < 24, om < 60 else { return nil }
            offset = (oh * 3600 + om * 60) * (s[i] == UInt8(ascii: "-") ? -1 : 1)
        }
        let whole = day * 86_400 + h * 3600 + min * 60 + sec - offset
        return Date(timeIntervalSince1970: Double(whole)).addingTimeInterval(fraction)
    }

    /// Days since 1970 of a date, and back (Howard Hinnant's `days_from_civil` and `civil_from_days`).
    private static func days(_ y: Int, _ m: Int, _ d: Int) -> Int {
        let y = m <= 2 ? y - 1 : y
        let era = (y >= 0 ? y : y - 399) / 400, year = y - era * 400
        let dayOfYear = (153 * (m + (m > 2 ? -3 : 9)) + 2) / 5 + d - 1
        return era * 146_097 + year * 365 + year / 4 - year / 100 + dayOfYear - 719_468
    }

    private static func civil(_ days: Int) -> (y: Int, m: Int, d: Int) {
        let z = days + 719_468
        let era = (z >= 0 ? z : z - 146_096) / 146_097, day = z - era * 146_097
        let year = (day - day / 1460 + day / 36_524 - day / 146_096) / 365
        let dayOfYear = day - (365 * year + year / 4 - year / 100), mp = (5 * dayOfYear + 2) / 153
        let m = mp + (mp < 10 ? 3 : -9)
        return (year + era * 400 + (m <= 2 ? 1 : 0), m, dayOfYear - (153 * mp + 2) / 5 + 1)
    }

    // MARK: All other forms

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

    private static func slow(_ string: String) -> Date? {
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
}

// MARK: - Lenient decoding

// The app and the server are updated at different times, so an answer can lack
// a field or have a word that is new. The rule for all types of the protocol:
//
// - A field marked `@Lenient` takes its default when it is missing or null.
//   That is normal and says nothing.
// - When its value cannot be read, a list keeps the elements that can be, and
//   anything else takes the default. `UnreadParts` hears of it.
// - A word that an `OpenEnum` does not know becomes its `unknownValue`.
//   `UnreadParts` hears of it.
// - All other fields are needed: without one of them the thing cannot be read.
//   A list drops it, and a single answer is an error the user sees.
// - An answer that is itself a list keeps what can be read, too. When that is
//   nothing, it is an error, because "you have no bots" would be wrong.

/// A type with a natural default, used when a field is missing or null.
public protocol HasDefaultValue {
    static var defaultValue: Self { get }
}

extension Array: HasDefaultValue { public static var defaultValue: Self { [] } }
extension Dictionary: HasDefaultValue { public static var defaultValue: Self { [:] } }
extension Optional: HasDefaultValue { public static var defaultValue: Self { nil } }
extension String: HasDefaultValue { public static var defaultValue: Self { "" } }
extension Bool: HasDefaultValue { public static var defaultValue: Self { false } }
extension Int: HasDefaultValue { public static var defaultValue: Self { 0 } }
extension Double: HasDefaultValue { public static var defaultValue: Self { 0 } }

/// A field the app can do without (the rule is above).
@propertyWrapper
public struct Lenient<Value: Decodable & HasDefaultValue>: Decodable {
    public var wrappedValue: Value
    public init(wrappedValue: Value) { self.wrappedValue = wrappedValue }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { wrappedValue = .defaultValue; return }
        do { wrappedValue = try c.decode(Value.self) } catch {
            // Two steps: a cast of nil to an optional type would succeed.
            if let list = Value.self as? any PartlyReadable.Type, let part = list.readable(from: decoder), let part = part as? Value {
                wrappedValue = part
            } else {
                UnreadParts.note(error, reading: Value.self)
                wrappedValue = .defaultValue
            }
        }
    }
}

extension Lenient: Encodable where Value: Encodable {
    public func encode(to encoder: any Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(wrappedValue)
    }
}
extension Lenient: Equatable where Value: Equatable {}
extension Lenient: Hashable where Value: Hashable {}
extension Lenient: Sendable where Value: Sendable {}

extension KeyedDecodingContainer {
    public func decode<V>(_ type: Lenient<V>.Type, forKey key: Key) throws -> Lenient<V> {
        try decodeIfPresent(type, forKey: key) ?? Lenient(wrappedValue: .defaultValue)
    }
}

/// A list of which a part can be read when the whole cannot.
protocol PartlyReadable {
    var isEmpty: Bool { get }
    /// Nil when it is no list at all.
    static func readable(from decoder: any Decoder) -> Self?
}

extension Array: PartlyReadable where Element: Decodable {
    static func readable(from decoder: any Decoder) -> Self? {
        try? decoder.singleValueContainer().decode([Attempt<Element>].self).compactMap(\.value)
    }
}

extension Dictionary: PartlyReadable where Key == String, Value: Decodable {
    static func readable(from decoder: any Decoder) -> Self? {
        try? decoder.singleValueContainer().decode([String: Attempt<Value>].self).compactMapValues(\.value)
    }
}

/// One element of a list; nil when it cannot be read.
private struct Attempt<Value: Decodable>: Decodable {
    var value: Value?
    init(from decoder: any Decoder) throws {
        do { value = try decoder.singleValueContainer().decode(Value.self) } catch { UnreadParts.note(error, reading: Value.self) }
    }
}

private struct Part<List: PartlyReadable>: Decodable {
    var list: List?
    init(from decoder: any Decoder) throws { list = List.readable(from: decoder) }
}

extension AcornJSON {
    /// What can be read of a list that cannot be read as a whole; nil when that is nothing.
    static func readablePart<T>(of type: T.Type, in data: Data) -> T? {
        func read<List: PartlyReadable>(_: List.Type) -> T? {
            guard let list = try? decoder.decode(Part<List>.self, from: data).list, !list.isEmpty else { return nil }
            return list as? T
        }
        return (type as? any PartlyReadable.Type).flatMap { read($0) }
    }
}

/// What this app could not read, each once: in the log, and in the text of
/// "Save Diagnostics…". Only names of fields, never a value: that may be
/// something of the user's.
public enum UnreadParts {
    private static let log = Logger(subsystem: "com.acorn.kit", category: "reading")
    private static let noted = OSAllocatedUnfairLock(initialState: Set<String>())

    /// Such as "Bot.status: unknown word".
    public static var list: [String] { noted.withLock { $0.sorted() } }

    static func note(_ error: any Error, reading type: Any.Type) {
        switch error as? DecodingError {
        case .keyNotFound(let key, let c): note(c.codingPath + [key], "missing", reading: type)
        case .valueNotFound(_, let c): note(c.codingPath, "null", reading: type)
        case .typeMismatch(let wanted, let c): note(c.codingPath, "not a \(wanted)", reading: type)  // stays English
        case .dataCorrupted(let c): note(c.codingPath, "damaged", reading: type)
        default: note([], "unreadable", reading: type)
        }
    }

    static func note(_ path: [any CodingKey], _ what: String, reading type: Any.Type) {
        let text = "\(path.reversed().lazy.compactMap(field).first ?? "\(type)"): \(what)"
        guard noted.withLock({ $0.insert(text).inserted }) else { return }
        log.error("Not understood: \(text, privacy: .public)")  // stays English
    }

    /// "Bot.status" for `Bot.CodingKeys.status`. Nil for a key that is no
    /// name in the code: a place in a list, or a key of a dictionary, which
    /// may be a word of the user.
    private static func field(_ key: any CodingKey) -> String? {
        let mirror = Mirror(reflecting: key)
        guard mirror.displayStyle == .enum, mirror.children.isEmpty else { return nil }
        // "AcornKit.Bot.(unknown context at $1132).CodingKeys": the keys are private.
        let owner = String(reflecting: type(of: key)).split(separator: ".").dropFirst().dropLast().filter { !$0.hasPrefix("(") }.joined(separator: ".")
        return "\(owner).\(key.stringValue)"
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
        let raw = try? c.decode(String.self)
        if let known = raw.flatMap(Self.init(rawValue:)) { self = known; return }
        // The server says "none" with an empty word or null.
        if raw != "", !c.decodeNil() { UnreadParts.note(c.codingPath, "unknown word", reading: Self.self) }  // stays English
        self = .unknownValue
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }

    public static var defaultValue: Self { unknownValue }
}
