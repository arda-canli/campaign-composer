import AVFoundation
import CoreGraphics
import CoreVideo
import Foundation
import ImageIO

// Compiles a numbered sequence of 1920x1080 JPEG/PNG frames + stereo WAV soundtrack
// into a high-bitrate H.264 + AAC MP4 using native Apple Silicon AVFoundation.
// Usage: encode_mp4 <frames_dir> <audio_wav> <out_mp4> <fps> <total_frames>

let args = CommandLine.arguments
guard args.count >= 6,
      let fps = Int32(args[4]),
      let totalFrames = Int(args[5]) else {
    fputs("Usage: encode_mp4 <frames_dir> <audio_wav> <out_mp4> <fps> <total_frames>\n", stderr)
    exit(1)
}

let framesDir = args[1]
let audioPath = args[2]
let outPath = args[3]
let width = 1920
let height = 1080

let tmpVideoURL = URL(fileURLWithPath: outPath + ".video.mov")
let outURL = URL(fileURLWithPath: outPath)
try? FileManager.default.removeItem(at: tmpVideoURL)
try? FileManager.default.removeItem(at: outURL)

// 1. Encode frames -> H.264 video-only MOV
let writer = try AVAssetWriter(outputURL: tmpVideoURL, fileType: .mov)
let videoSettings: [String: Any] = [
    AVVideoCodecKey: AVVideoCodecType.h264,
    AVVideoWidthKey: width,
    AVVideoHeightKey: height,
    AVVideoCompressionPropertiesKey: [
        AVVideoAverageBitRateKey: 12_000_000,
        AVVideoProfileLevelKey: AVVideoProfileLevelH264HighAutoLevel,
        AVVideoMaxKeyFrameIntervalKey: Int(fps) * 2,
    ],
]
let writerInput = AVAssetWriterInput(mediaType: .video, outputSettings: videoSettings)
writerInput.expectsMediaDataInRealTime = false

let pixelAttrs: [String: Any] = [
    kCVPixelBufferPixelFormatTypeKey as String: Int(kCVPixelFormatType_32BGRA),
    kCVPixelBufferWidthKey as String: width,
    kCVPixelBufferHeightKey as String: height,
    kCVPixelBufferCGImageCompatibilityKey as String: true,
    kCVPixelBufferCGBitmapContextCompatibilityKey as String: true,
]
let adaptor = AVAssetWriterInputPixelBufferAdaptor(
    assetWriterInput: writerInput,
    sourcePixelBufferAttributes: pixelAttrs
)

writer.add(writerInput)
guard writer.startWriting() else {
    fputs("Failed to start writing: \(writer.error?.localizedDescription ?? "unknown")\n", stderr)
    exit(1)
}
writer.startSession(atSourceTime: .zero)

let colorSpace = CGColorSpaceCreateDeviceRGB()
let bitmapInfo = CGBitmapInfo.byteOrder32Little.rawValue | CGImageAlphaInfo.premultipliedFirst.rawValue

for i in 0..<totalFrames {
    while !writerInput.isReadyForMoreMediaData {
        Thread.sleep(forTimeInterval: 0.002)
    }
    let framePath = String(format: "%@/frame_%05d.jpg", framesDir, i)
    guard let src = CGImageSourceCreateWithURL(URL(fileURLWithPath: framePath) as CFURL, nil),
          let cgImg = CGImageSourceCreateImageAtIndex(src, 0, nil) else {
        fputs("Failed to load frame \(framePath)\n", stderr)
        exit(1)
    }
    var pbOpt: CVPixelBuffer?
    guard let pool = adaptor.pixelBufferPool else {
        fputs("Pixel buffer pool unavailable\n", stderr)
        exit(1)
    }
    let status = CVPixelBufferPoolCreatePixelBuffer(kCFAllocatorDefault, pool, &pbOpt)
    guard status == kCVReturnSuccess, let pb = pbOpt else {
        fputs("Failed to allocate pixel buffer\n", stderr)
        exit(1)
    }
    CVPixelBufferLockBaseAddress(pb, [])
    if let ctx = CGContext(
        data: CVPixelBufferGetBaseAddress(pb),
        width: width,
        height: height,
        bitsPerComponent: 8,
        bytesPerRow: CVPixelBufferGetBytesPerRow(pb),
        space: colorSpace,
        bitmapInfo: bitmapInfo
    ) {
        ctx.draw(cgImg, in: CGRect(x: 0, y: 0, width: width, height: height))
    }
    CVPixelBufferUnlockBaseAddress(pb, [])

    let pts = CMTime(value: CMTimeValue(i), timescale: fps)
    if !adaptor.append(pb, withPresentationTime: pts) {
        fputs("Failed to append frame \(i): \(writer.error?.localizedDescription ?? "unknown")\n", stderr)
        exit(1)
    }
}

writerInput.markAsFinished()
let writeSem = DispatchSemaphore(value: 0)
writer.finishWriting { writeSem.signal() }
writeSem.wait()
if writer.status != .completed {
    fputs("Video encode failed: \(writer.error?.localizedDescription ?? "unknown")\n", stderr)
    exit(1)
}
print("Video track encoded (\(totalFrames) frames @ \(fps)fps).")

// 2. Mux video + WAV audio -> final H.264 + AAC MP4
let videoAsset = AVURLAsset(url: tmpVideoURL)
let audioAsset = AVURLAsset(url: URL(fileURLWithPath: audioPath))
let comp = AVMutableComposition()

let loadSem = DispatchSemaphore(value: 0)
var videoTrack: AVAssetTrack?
var audioTrack: AVAssetTrack?
var videoDur = CMTime.zero

Task {
    do {
        videoTrack = try await videoAsset.loadTracks(withMediaType: .video).first
        audioTrack = try await audioAsset.loadTracks(withMediaType: .audio).first
        videoDur = try await videoAsset.load(.duration)
    } catch {
        fputs("Track load error: \(error)\n", stderr)
    }
    loadSem.signal()
}
loadSem.wait()

guard let vt = videoTrack, let at = audioTrack else {
    fputs("Missing video or audio track for muxing\n", stderr)
    exit(1)
}

let compV = comp.addMutableTrack(withMediaType: .video, preferredTrackID: kCMPersistentTrackID_Invalid)!
let compA = comp.addMutableTrack(withMediaType: .audio, preferredTrackID: kCMPersistentTrackID_Invalid)!
try compV.insertTimeRange(CMTimeRange(start: .zero, duration: videoDur), of: vt, at: .zero)
try compA.insertTimeRange(CMTimeRange(start: .zero, duration: videoDur), of: at, at: .zero)

guard let exporter = AVAssetExportSession(asset: comp, presetName: AVAssetExportPreset1920x1080) else {
    fputs("Failed to create AVAssetExportSession\n", stderr)
    exit(1)
}
exporter.outputURL = outURL
exporter.outputFileType = .mp4
exporter.shouldOptimizeForNetworkUse = true

let expSem = DispatchSemaphore(value: 0)
exporter.exportAsynchronously { expSem.signal() }
expSem.wait()

try? FileManager.default.removeItem(at: tmpVideoURL)

if exporter.status != .completed {
    fputs("Mux export failed: \(exporter.error?.localizedDescription ?? "unknown")\n", stderr)
    exit(1)
}
let sizeKB = (try? FileManager.default.attributesOfItem(atPath: outPath)[.size] as? Int64 ?? 0) ?? 0
print("Muxed final MP4: \(outPath) (\(sizeKB / 1024) KB, \(String(format: "%.2f", CMTimeGetSeconds(videoDur)))s)")
