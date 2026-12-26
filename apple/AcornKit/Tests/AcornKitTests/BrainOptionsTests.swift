import Testing
@testable import AcornKit

@Suite("Options of a brain")
struct BrainOptionsTests {
    private func model(_ id: String, _ options: [ModelOption]) -> ModelInfo {
        ModelInfo(id: id, name: id, description: nil, contextWindow: nil, options: options)
    }
    private let effort = ModelOption(id: "effort", name: "Effort", values: ["high", "default", "low", "medium"], default: "default")

    @Test func aScaleIsPutInOrder() throws {
        let level = try #require(BrainLevel(option: effort, value: "medium"))
        #expect(level.values == ["low", "medium", "high"])
        #expect(level.automatic == "default")
        #expect(level.index == 1)
        #expect(try #require(BrainLevel(option: effort, value: nil)).index == nil)
    }

    @Test func wordsNobodyKnowsKeepTheOrderOfTheAgent() throws {
        let values = ["turbo", "calm", "wild"]
        #expect(BrainLevel(option: ModelOption(id: "effort", name: "Effort", values: values), value: nil)?.values == values)
        #expect(BrainLevel(option: ModelOption(id: "color", name: "Color", values: values), value: nil) == nil)
        #expect(BrainLevel(option: ModelOption(id: "effort", name: "Effort", values: ["low", "high"]), value: nil) == nil)
    }

    @Test func stepsEndAtBothEnds() {
        let models = [model("m", [effort])]
        func step(_ value: String?, _ by: Int) -> String? {
            BrainLevel.stepped(.acp("a", model: "m", options: value.map { ["effort": $0, "speed": "fast"] }), models: models, by: by)?.options?["effort"]
        }
        #expect(step("low", 1) == "medium")
        #expect(step("high", 1) == nil)
        #expect(step("low", -1) == nil)
        // From automatic up is the least, down is the most.
        #expect(step(nil, 1) == "low")
        #expect(step(nil, -1) == "high")
        #expect(BrainLevel.stepped(.acp("a", model: "other"), models: models, by: 1) == nil)
    }

    @Test func oneOptionIsSetAndTheOthersStay() {
        let brain = Brain.acp("a", model: "m", options: ["speed": "fast", "effort": "low"])
        #expect(brain.setting("effort", to: "high") == .acp("a", model: "m", options: ["speed": "fast", "effort": "high"]))
        #expect(Brain.acp("a").setting("effort", to: "high").options == ["effort": "high"])
    }

    @Test func aModelKeepsOnlyOptionsItHas() {
        let m = model("m", [effort, ModelOption(id: "speed", name: "Speed", values: ["slow"])])
        #expect(m.kept(["effort": "high", "speed": "fast", "gone": "x"]) == ["effort": "high"])
        #expect(m.kept(["speed": "fast"]) == nil)
        #expect(m.kept(nil) == nil)
    }

    @Test func switchesHaveAnOffAndAnOnValue() throws {
        let s = try #require(ModelOption(id: "fast", name: "Fast", values: ["true", "false"]).switchValues)
        #expect(s.off == "false" && s.on == "true")
        #expect(ModelOption(id: "x", name: "X", values: ["low", "high"]).switchValues == nil)
        #expect(["xhigh", "true", "ultrathink"].map(ModelOption.label) == ["X-High", "On", "Ultrathink"])
    }
}
