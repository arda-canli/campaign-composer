// Whether this browser can make a WebGL context at all, asked before the three.js chunk is
// fetched: a visitor who cannot draw it should not download it either.
export function hasWebGL(): boolean {
  try {
    const probe = document.createElement('canvas')
    const gl = (probe.getContext('webgl2') ?? probe.getContext('webgl')) as WebGLRenderingContext | WebGL2RenderingContext | null
    if (!gl) return false
    // The probe's context is not the scene's: give it back at once (a page may hold only so many).
    gl.getExtension('WEBGL_lose_context')?.loseContext()
    return true
  } catch {
    return false
  }
}
