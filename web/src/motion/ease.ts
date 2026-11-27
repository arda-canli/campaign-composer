/** An easing function: p in [0, 1] in, eased progress out. */
export type EaseFn = (p: number) => number

export interface Eases {
  linear: EaseFn
  in: EaseFn
  out: EaseFn
  inOut: EaseFn
  quad: EaseFn
  /** Sine in-out: the smooth, human-handled motion (signature, stamp landing). */
  human: EaseFn
  /** Overshoot by `s` (default 1.7) and settle at 1: the mechanical pop. */
  back(s?: number): EaseFn
  /** n hard stops: the mechanical, indexed step. */
  steps(n: number): EaseFn
}

/**
 * Easing functions, p in [0, 1]. Mechanical: steps(n), back(s). Human: human (sine in-out).
 * (The source also registered three of these with GSAP; D-019 drops GSAP.)
 */
export const ease: Eases = {
  linear: (p) => p,
  in: (p) => p * p * p,
  out: (p) => 1 - Math.pow(1 - p, 3),
  inOut: (p) => (p < 0.5 ? 4 * p * p * p : 1 - Math.pow(-2 * p + 2, 3) / 2),
  quad: (p) => (p < 0.5 ? 2 * p * p : 1 - Math.pow(-2 * p + 2, 2) / 2),
  human: (p) => -(Math.cos(Math.PI * p) - 1) / 2,
  back: (s = 1.7) => (p) => {
    const q = p - 1
    return 1 + (s + 1) * q * q * q + s * q * q
  },
  steps: (n) => (p) => (p >= 1 ? 1 : Math.floor(p * n) / n),
}
