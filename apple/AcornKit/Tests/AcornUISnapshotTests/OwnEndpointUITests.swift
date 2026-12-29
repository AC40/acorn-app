import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("Setup of an endpoint of the user")
@MainActor
struct OwnEndpointUITests {
    let p = Snapshot.platform

    private func endpoint(_ kind: String, _ more: String = #""models":[{"id":"m1","name":"M 1"},{"id":"m2","name":"M 2"}],"lastError":null"#) throws -> ProviderInfo {
        let json = #"{"id":"custom-1","name":"Team gateway","kind":"\#(kind)","purpose":"brain","configured":true,"baseUrl":"https://gateway.example.com","keyHint":"sk-…42aa",\#(more)}"#
        return try AcornJSON.decoder.decode(ProviderInfo.self, from: Data(json.utf8))
    }

    private var withoutAList: String {
        #""models":[],"typedModels":[],"noModelList":true,"lastError":"The endpoint did not list its models (HTTP 404). Check the URL, or type the model ids.""#
    }

    @Test func theRowNamesTheFormatNotTheKey() throws {
        #expect(try endpoint("anthropic_compatible").status == "Anthropic-compatible · 2 models")
        #expect(try endpoint("openai_compatible").status == "OpenAI-compatible · 2 models")
        #expect(try endpoint("anthropic_compatible", withoutAList).status == "Anthropic-compatible")
        #expect(ProviderKind.anthropicCompatible.words.address?.example != ProviderKind.openaiCompatible.words.address?.example)
        #expect(ProviderKind.anthropic.words.address == nil)
    }

    @Test(.pictures) func theSetupAsksForTheFormat() async throws {
        let app = await Stage.app()
        let store = app.store!
        await Snapshot.record("\(p)-endpoint-new", size: Stage.sheet, schemes: .both, settle: 0.8) {
            ProviderKeySheet(id: "custom-1", kind: .openaiCompatible).environment(app).environment(store)
        }
        let anthropic = try endpoint("anthropic_compatible")
        await Snapshot.record("\(p)-endpoint-anthropic-format", size: Stage.sheet, schemes: .both, settle: 0.8) {
            ProviderKeySheet(id: anthropic.id, kind: anthropic.kind, existing: anthropic).environment(app).environment(store)
        }
        let silent = try endpoint("anthropic_compatible", withoutAList)
        await Snapshot.record("\(p)-endpoint-without-model-list", size: Stage.sheet, schemes: .both, settle: 0.8) {
            ProviderKeySheet(id: silent.id, kind: silent.kind, existing: silent).environment(app).environment(store)
        }
    }
}
