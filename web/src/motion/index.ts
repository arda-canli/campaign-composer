// The motion library of the approved mocks (docs/design/final/motion.js), as typed
// modules. Every animation resolves true when it completed and false when it was
// cancelled or superseded, and never rejects.
//
// Where the port deliberately differs from motion.js (the frame-by-frame parity tests cover
// everything else):
//  - SlipStep.ms is optional (FE2b): a step without it plays for the slip's minimum and shows no time.
//  - A conveyor's finish() and run() after destroy() do nothing and fire no callbacks (FE2b): a
//    screen that was unmounted can still get a late live event.
//  - Every English word a module writes itself (stamps, aria-labels, the jam tags, the toast's close
//    label) is an optional `labels` argument whose default is the source's English (I18N-7).
//  - Follow modes (FE2c) are additions with no counterpart in the source: slipFollow, tapeStream and
//    tearOff, conveyorFollow and audienceDots. They show what a stream has said and play no script
//    of their own; the replays above are untouched.
export { ease, type EaseFn, type Eases } from './ease'
export { setFrameClock, type FrameClock } from './job'
export { reduced } from './reduced'
export { format } from './format'
export { flap, type FlapOptions } from './flap'
export { punch, unpunch, type ChipLabels, type PunchOptions, type UnpunchOptions } from './chips'
export { tape, tapeStream, tearOff, type TapeOptions, type TapeStream, type TapeStreamOptions } from './tape'
export { slip, slipFollow, type SlipFollower, type SlipLabels, type SlipOptions, type SlipPhase, type SlipRow, type SlipRowState, type SlipStep } from './slip'
export { signature, type SignatureOptions } from './signature'
export { stamp, type StampOptions } from './stamp'
export { circle, type CircleOptions } from './circle'
export {
  conveyor,
  conveyorFollow,
  conveyorTimeline,
  type ConveyorLabels,
  type ConveyorChannel,
  type ConveyorController,
  type ConveyorFollower,
  type ConveyorFollowOptions,
  type ConveyorFollowState,
  type ConveyorEventInfo,
  type ConveyorEventName,
  type ConveyorOptions,
  type ConveyorState,
  type ConveyorTickInfo,
  type ConveyorTimeline,
  type FollowEventName,
  type FollowTicketInfo,
  type FollowTicketState,
  type RetryTicket,
  type TicketInfo,
} from './conveyor'
export {
  audienceDots,
  constellation,
  CONSTELLATION_MAX_DOTS,
  type AudienceDots,
  type ConstellationChannel,
  type ConstellationController,
  type ConstellationOptions,
  type ConstellationPoint,
  type ConstellationStats,
} from './constellation'
export { counterGSM, type SmsAnalysis, type SmsEncoding } from './gsm'
export {
  drawer,
  tabs,
  toast,
  upgrade,
  type DrawerController,
  type TabChangeDetail,
  type TabsController,
  type ToastHandle,
  type ToastOptions,
  type ToastTone,
} from './ui'
