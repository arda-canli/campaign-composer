// Fetches the cloud's code, in its own chunk, when the audience scene is near: three.js and the scene
// that draws with it. It is a dynamic import of a module nothing else imports, so the app's entry
// chunk and every other route never carry it.
import type { SceneKit } from './seams'

export async function loadScene(): Promise<SceneKit> {
  return import('./sceneKit')
}
