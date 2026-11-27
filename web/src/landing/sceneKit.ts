// Everything the three.js cloud needs, as one lazy chunk: the classes of three the scene constructs
// (named one by one so the bundler keeps only them, not the library's whole namespace), and the
// scene and the cloud's data with them. loadScene.ts imports this dynamically, and nothing else
// imports it, so the page's entry chunk and every other route are free of all of it
// (scripts/check-lazy-three.mjs fails the build if that stops being true).
import { BufferAttribute, BufferGeometry, DynamicDrawUsage, Group, PerspectiveCamera, Points, Scene, ShaderMaterial, WebGLRenderer } from 'three'
import { buildCloud } from './points'
import { createAudienceScene } from './scene'
import type { ThreeLike } from './scene'

export const three = { BufferAttribute, BufferGeometry, DynamicDrawUsage, Group, PerspectiveCamera, Points, Scene, ShaderMaterial, WebGLRenderer } as unknown as ThreeLike
export { buildCloud, createAudienceScene }
