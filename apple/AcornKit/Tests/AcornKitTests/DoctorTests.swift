import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite("Check Server")
struct DoctorTests {
    private struct Canned: HTTPTransport {
        var body: String
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    @Test func theChecksAreRead() async throws {
        let json = #"{"checks":[{"id":"key","name":"Key","state":"warn","message":"open","hint":"h","canFix":true,"command":"chmod 600 x"},{"id":"new","name":"New","state":"odd","message":"m","canFix":false,"page":"somewhere"},{"id":"disk","name":"Disk","state":"ok","message":"m"}]}"#
        let checks = try await APIClient(baseURL: Fixtures.serverURL, token: "t", transport: Canned(body: json)).checkServer()
        #expect(checks.map(\.state) == [.warn, .warn, .ok])
        #expect(checks[0].canFix && checks[0].command == "chmod 600 x" && checks[1].page == .unknown && !checks[2].canFix)
    }
}
