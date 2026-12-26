import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite("Reading JSON and dates")
struct CodingTests {
    struct Probe: Codable, Hashable {
        var a: Int
        var b: Double?
        var c: [String: [Date]] = [:]
        var d: URL?
        var e = Data()
        var f = JSONValue.null
    }

    /// Payloads read straight from the value are the same as after writing it out and reading it again.
    @Test func payloadsWithoutARoundTrip() throws {
        for name in ["thr_pip", "thr_scout", "thr_fern", "thr_mabel"] {
            for item in Fixtures.items(name) {
                let text = try AcornJSON.encoder.encode(item)
                #expect(try AcornJSON.decoder.decode(Item.self, from: text).payload == item.payload, "\(item.id)")
            }
        }
        let probe = Probe(a: 9_007_199_254_740_991, b: 0.1, c: ["x": [Date(timeIntervalSince1970: 1_790_000_000.25)], "": []],
                          d: URL(string: "https://example.com/a?b=c"), e: Data([1, 2, 3]), f: ["k": [1, nil, true, "s", 2.5]])
        #expect(try JSONValue(encoding: probe).decode(Probe.self) == probe)
    }

    /// The same mistakes are refused, and named the same.
    @Test(arguments: [#"{"a":1.5,"c":{},"e":"","f":0}"#, #"{"a":"1","c":{},"e":"","f":0}"#, #"{"c":{},"e":"","f":0}"#, #"{"a":1,"c":{"x":["no"]},"e":"","f":0}"#,
                      #"{"a":null,"c":{},"e":"","f":0}"#, #"{"a":1,"c":{},"e":"*","f":0}"#, #"{"a":1e30,"c":{},"e":"","f":0}"#, "[1]"])
    func mistakes(_ json: String) throws {
        func kind(_ read: () throws -> Probe) -> String {
            do { _ = try read(); return "fine" } catch let e as DecodingError {
                switch e {
                case .typeMismatch: return "type"
                case .valueNotFound: return "null"
                case .keyNotFound: return "missing"
                case .dataCorrupted: return "corrupted"
                @unknown default: return "other"
                }
            } catch { return "other" }
        }
        let value = try AcornJSON.decoder.decode(JSONValue.self, from: Data(json.utf8))
        let direct = kind { try value.decode(Probe.self) }
        #expect(direct == kind { try AcornJSON.decoder.decode(Probe.self, from: Data(json.utf8)) })
        #expect(direct != "fine")
    }

    /// Dates are read and written as the system's own formatter does it.
    @Test func datesAreTheSystemsDates() {
        let plain = ISO8601DateFormatter(), exact = ISO8601DateFormatter()
        exact.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        // Every 11 days and a bit, from 1900 to 2100.
        for i in 0..<6_700 {
            let date = Date(timeIntervalSince1970: -2_208_988_800 + Double(i) * 951_787.25)
            let whole = plain.string(from: date)
            #expect(RFC3339.parse(whole) == plain.date(from: whole), "\(whole)")
            let text = RFC3339.format(date)
            #expect(text == exact.string(from: date))
            #expect(RFC3339.parse(text) == date, "\(text)")
        }
    }

    @Test func dateForms() {
        let nine = 1_797_584_400.0
        for (text, seconds) in ["2026-12-18T09:00:00Z": nine, "2026-12-18T09:00:00.5Z": nine + 0.5, "2026-12-18T09:00:00+02:00": nine - 7200,
                                "2026-12-18T09:00:00.25-05:30": nine + 19_800.25, "2024-02-29T23:59:59Z": 1_709_251_199] {
            #expect(RFC3339.parse(text)?.timeIntervalSince1970 == seconds, "\(text)")
        }
        // Nanoseconds, as Go writes them.
        #expect(abs((RFC3339.parse("2026-12-18T09:00:00.123456789Z")?.timeIntervalSince1970 ?? 0) - nine - 0.123456789) < 1e-6)
        for bad in ["", "x", "2026-12-18", "2026-12-18 09:00:00Z", "2026-13-01T00:00:00Z", "2026-12-18T09:00:00", "2026-12-18T09:00"] {
            #expect(RFC3339.parse(bad) == nil, "\(bad)")
        }
    }
}
