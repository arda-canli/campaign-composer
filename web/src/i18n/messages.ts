import { locale } from './locale'

/** Strings, or functions of typed arguments that return one (plurals, numbers, names), nested as needed. */
export type Dict = { [key: string]: string | ((...args: never[]) => string) | Dict }

/** The same keys and the same argument lists as `T`: the type checker proves a translation is complete. */
export type Translation<T> = {
  [K in keyof T]: T[K] extends (...args: infer A) => string ? (...args: A) => string : T[K] extends string ? string : Translation<T[K]>
}

/**
 * Two dictionaries with one shape. The returned function reads the locale on every call, so calling
 * it inside a template, a computed or a helper that a computed uses re-runs on a language switch.
 * Never keep its result in a module-level constant.
 */
export function defineMessages<T extends Dict>(en: T, tr: NoInfer<Translation<T>>): () => Translation<T> {
  const english = en as unknown as Translation<T>
  return () => (locale() === 'tr' ? tr : english)
}
