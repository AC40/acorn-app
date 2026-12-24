import Foundation

/// Makes an .m4a from AAC packets, with the index at the front, so that it
/// starts to play at once while it is still being loaded. Nothing is packed
/// again: three hours take about a second.
enum M4AFile {
    /// `samples`: the length to play; `priming`: what to leave out before it.
    static func write(packets: [Range<Int>], of data: Data, padding: Data, count: Int, samples: Int, priming: Int, to url: URL) throws {
        let own = min(packets.count, count)
        var sizes = packets.prefix(own).map { UInt32($0.count) }
        sizes.append(contentsOf: repeatElement(UInt32(padding.count), count: count - own))
        let bytes = sizes.reduce(0) { $0 + Int($1) }
        guard count > 0, bytes < Int(UInt32.max) - 16 * 1024 * 1024 else { throw RecorderProblem.empty }

        let type = box("ftyp", ascii("M4A ") + u32(0) + ascii("M4A ") + ascii("mp42") + ascii("isom"))
        // The place of the sound depends on the size of the index, which does
        // not depend on the place: make it twice.
        let size = moov(sizes, first: 0, samples: samples, priming: priming).count
        let first = type.count + size + 8
        let head = type + moov(sizes, first: UInt32(first), samples: samples, priming: priming) + u32(UInt32(bytes + 8)) + ascii("mdat")

        let temporary = url.appendingPathExtension("part")
        do {
            guard FileManager.default.createFile(atPath: temporary.path, contents: nil) else {
                throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
            }
            FileCare.protect(temporary)
            let out = try FileHandle(forWritingTo: temporary)
            defer { try? out.close() }
            try out.write(contentsOf: head)
            var piece = Data()
            piece.reserveCapacity(1 << 20)
            for i in 0..<count {
                piece.append(i < own ? data[packets[i]] : padding)
                if piece.count > 1 << 20 { try out.write(contentsOf: piece); piece.removeAll(keepingCapacity: true) }
            }
            try out.write(contentsOf: piece)
            try out.synchronize()
            guard try out.offset() == UInt64(head.count + bytes) else { throw RecorderProblem.diskFailed("The file is not whole.") }
            try? FileManager.default.removeItem(at: url)
            try FileManager.default.moveItem(at: temporary, to: url)
        } catch {
            try? FileManager.default.removeItem(at: temporary)
            throw RecorderProblem.disk(error)
        }
    }

    // MARK: Boxes (ISO/IEC 14496-12 and -14)

    private static func moov(_ sizes: [UInt32], first: UInt32, samples: Int, priming: Int) -> Data {
        let rate = UInt32(Track.rate)
        let media = UInt64(sizes.count * AACEncoder.packetSamples)
        let play = max(0, min(samples, Int(media) - priming))
        let long = media > UInt64(UInt32.max)
        func t(_ v: UInt64) -> Data { long ? u64(v) : u32(UInt32(v)) }
        let version: UInt32 = long ? 1 << 24 : 0
        var matrix = Data()
        for x in [0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x4000_0000] as [UInt32] { matrix.append(u32(x)) }

        let mvhd = box("mvhd", u32(version), t(0), t(0), u32(rate), t(media), u32(0x10000), u16(0x100), zeros(10), matrix, zeros(24), u32(2))
        let tkhd = box("tkhd", u32(version | 7), t(0), t(0), u32(1), u32(0), t(media), zeros(8), u16(0), u16(0), u16(0x100), u16(0), matrix, u32(0), u32(0))
        let mdhd = box("mdhd", u32(version), t(0), t(0), u32(rate), t(media), u16(0x55C4), u16(0))
        let hdlr = box("hdlr", u32(0), u32(0), ascii("soun"), zeros(12), ascii("Sound"), Data([0]))
        let smhd = box("smhd", u32(0), u32(0))
        let dinf = box("dinf", box("dref", u32(0), u32(1), box("url ", u32(1))))

        // AAC LC, 48 kHz, one channel.
        let config = Data([0x11, 0x88])
        let bit = UInt32(AACEncoder.bitRate)
        let decoder = descriptor(4, Data([0x40, 0x15, 0, 0, 0]) + u32(bit * 2) + u32(bit) + descriptor(5, config))
        let esds = box("esds", u32(0), descriptor(3, u16(1) + Data([0]) + decoder + descriptor(6, Data([2]))))
        let mp4a = box("mp4a", zeros(6), u16(1), zeros(8), u16(1), u16(16), u32(0), u32(rate << 16), esds)
        let stsd = box("stsd", u32(0), u32(1), mp4a)
        let stts = box("stts", u32(0), u32(1), u32(UInt32(sizes.count)), u32(UInt32(AACEncoder.packetSamples)))

        // One chunk for about a second: players jump by chunks.
        let per = 47
        let chunks = (sizes.count + per - 1) / per
        let rest = sizes.count % per
        var stsc = u32(1) + u32(UInt32(min(per, sizes.count))) + u32(1)
        var entries: UInt32 = 1
        if rest > 0, chunks > 1 { stsc += u32(UInt32(chunks)) + u32(UInt32(rest)) + u32(1); entries = 2 }
        var stsz = Data(capacity: sizes.count * 4)
        var stco = Data(capacity: chunks * 4)
        var at = first
        for (i, s) in sizes.enumerated() {
            if i % per == 0 { stco += u32(at) }
            stsz += u32(s)
            at += s
        }
        let stbl = box("stbl", stsd, stts, box("stsc", u32(0), u32(entries), stsc), box("stsz", u32(0), u32(0), u32(UInt32(sizes.count)), stsz), box("stco", u32(0), u32(UInt32(chunks)), stco))
        let minf = box("minf", smhd, dinf, stbl)


        // Where the sound begins and ends inside the packets, the way Apple's
        // own tools write it. (With an edit list beside it, or instead of it,
        // AVFoundation leaves the start out twice.)
        func hex(_ v: Int, _ digits: Int = 8) -> String { let h = String(v, radix: 16, uppercase: true); return String(repeating: "0", count: max(0, digits - h.count)) + h }
        let gapless = " 00000000 \(hex(priming)) \(hex(Int(media) - priming - play)) \(hex(play, 16))" + String(repeating: " 00000000", count: 8)
        let item = box("----", box("mean", u32(0), ascii("com.apple.iTunes")), box("name", u32(0), ascii("iTunSMPB")), box("data", u32(1), u32(0), ascii(gapless)))
        let list = box("hdlr", u32(0), u32(0), ascii("mdir"), ascii("appl"), zeros(9))
        let udta = box("udta", box("meta", u32(0), list, box("ilst", item)))
        return box("moov", mvhd, box("trak", tkhd, box("mdia", mdhd, hdlr, minf)), udta)
    }

    private static func box(_ type: String, _ body: Data...) -> Data {
        let n = body.reduce(8) { $0 + $1.count }
        var d = u32(UInt32(n))
        d.append(ascii(type))
        for b in body { d.append(b) }
        return d
    }
    private static func descriptor(_ tag: UInt8, _ body: Data) -> Data { Data([tag, 0x80, 0x80, 0x80, UInt8(body.count)]) + body }
    private static func ascii(_ s: String) -> Data { Data(s.utf8) }
    private static func zeros(_ n: Int) -> Data { Data(count: n) }
    private static func u16(_ v: UInt16) -> Data { withUnsafeBytes(of: v.bigEndian) { Data($0) } }
    private static func u32(_ v: UInt32) -> Data { withUnsafeBytes(of: v.bigEndian) { Data($0) } }
    private static func u64(_ v: UInt64) -> Data { withUnsafeBytes(of: v.bigEndian) { Data($0) } }
}
