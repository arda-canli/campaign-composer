// jsdom has no showModal/close. These do what the browser's do to `open` and to the close
// event, which is all the drawer's behaviour depends on (the same stand-in as motion/ui.test.ts).
import { afterEach, beforeEach } from 'vitest'

export function useDialogStub(): void {
  beforeEach(() => {
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.setAttribute('open', '')
      },
    })
    Object.defineProperty(HTMLDialogElement.prototype, 'close', {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.removeAttribute('open')
        this.dispatchEvent(new Event('close'))
      },
    })
  })
  afterEach(() => {
    delete (HTMLDialogElement.prototype as { showModal?: unknown }).showModal
    delete (HTMLDialogElement.prototype as { close?: unknown }).close
  })
}
