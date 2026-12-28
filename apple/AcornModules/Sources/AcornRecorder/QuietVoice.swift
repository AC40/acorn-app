import Accelerate

struct QuietVoice {
    static let wanted: Float = 0.03
    static let mostGain: Float = 60
    private static let leastVoice: Float = 0.00025
    private static let othersSpeak: Float = 0.003
    private static let loudPiece: Float = 0.1
    private static let highestPeak: Float = 0.9

    private var floor: Float = 0.0001
    private var voice: Float?
    private(set) var gain: Float = 1

    mutating func raise(_ samples: [Float], others: [Float]?) -> [Float] {
        guard !samples.isEmpty else { return samples }
        let loud = vDSP.rootMeanSquare(samples), peak = vDSP.maximumMagnitude(samples)
        learn(loud, othersAreQuiet: others.map { $0.isEmpty || vDSP.rootMeanSquare($0) < Self.othersSpeak } ?? true)
        let wished = voice.map { min(Self.mostGain, max(1, Self.wanted / $0)) } ?? 1
        let ceiling = max(1, min(Self.loudPiece / max(loud, .leastNormalMagnitude), Self.highestPeak / max(peak, .leastNormalMagnitude)))
        let from = min(gain, ceiling), to = min(wished, ceiling)
        gain = to
        if from == 1, to == 1 { return samples }
        return vDSP.multiply(samples, vDSP.ramp(withInitialValue: from, increment: (to - from) / Float(samples.count), count: samples.count))
    }

    private mutating func learn(_ loud: Float, othersAreQuiet: Bool) {
        floor = loud < floor ? floor * 0.8 + loud * 0.2 : min(0.002, floor * 1.005 + 0.0000001)
        guard othersAreQuiet, loud > max(Self.leastVoice, floor * 4) else { return }
        voice = voice.map { $0 + (loud - $0) * (loud > $0 ? 0.25 : 0.05) } ?? loud
    }
}
