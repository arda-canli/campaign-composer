// What the landing asks of the browser before it draws the cloud, as an injection point: tests
// provide their own, so no test needs a GPU or a real chunk fetch. The defaults are the real ones.
import type { InjectionKey } from 'vue'
import { loadScene } from './loadScene'
import type { buildCloud } from './points'
import type { createAudienceScene, ThreeLike } from './scene'
import { hasWebGL } from './webgl'

/** The lazy chunk's contents: three, and the scene and cloud built on it. */
export interface SceneKit {
  three: ThreeLike
  createAudienceScene: typeof createAudienceScene
  buildCloud: typeof buildCloud
}

export interface LandingSeams {
  /** Whether WebGL can be had at all (checked before anything is fetched). */
  hasWebGL(): boolean
  /** Fetches the cloud's chunk. */
  loadScene(): Promise<SceneKit>
}

export const LANDING_SEAMS: InjectionKey<LandingSeams> = Symbol('landing-seams')

export const defaultSeams: LandingSeams = { hasWebGL, loadScene }
