import Foundation
import Observation

extension AcornStore {
    public func refreshSkills() async {
        await refresh({ try await self.api.skills() }) { self.take(skills: $0) }
    }

    public func loadSkills() async throws {
        try await readList({ try await self.api.skills() }) { self.take(skills: $0) }
    }

    @discardableResult
    public func addSkill(_ input: SkillInput) async throws -> Skill {
        let skill = try await api.createSkill(input)
        upsertSkill(skill)
        return skill
    }

    @discardableResult
    public func updateSkill(_ name: String, content: String) async throws -> Skill {
        let skill = try await api.updateSkill(name, content: content)
        upsertSkill(skill)
        return skill
    }

    public func deleteSkill(_ name: String) async throws {
        try await api.deleteSkill(name)
        skills.removeAll { $0.name == name }
    }

    private func upsertSkill(_ skill: Skill) {
        var s = skill
        s.content = nil
        skills.upsert(s)
        take(skills: skills)
    }

    public func loadCommands(botId: String) async {
        guard agentCommands[botId] == nil else { return }
        if let list = try? await api.commands(bot: botId) { agentCommands[botId] = list }
    }

    public func indexedFiles(root: FileRoot, depth: Int = 3, limit: Int = 800) async -> [FileEntry] {
        let key = root.queryValue
        if let hit = fileIndex[key], Date().timeIntervalSince(hit.at) < 60 { return hit.entries }
        var out: [FileEntry] = []
        var seen = Set<String>()
        var queue: [(path: String, level: Int)] = [("/", 1)]
        var listed = 0
        while !queue.isEmpty, out.count < limit, listed < 30 {
            let (path, level) = queue.removeFirst()
            listed += 1
            guard let entries = try? await api.files(root: root, path: path) else {
                if level == 1 { return [] }
                continue
            }
            for e in entries where seen.insert(e.path).inserted {
                if e.name.hasPrefix(".") { continue }
                out.append(e)
                if e.isDir, level < depth { queue.append((e.path, level + 1)) }
            }
        }
        fileIndex[key] = (Date(), out)
        return out
    }
}
