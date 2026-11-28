import { m } from './messages'
import { toast, type ToastHandle, type ToastOptions } from '@/motion'

export interface ToastAction {
  label: string
  onClick: () => void
}

export interface ShowToastOptions extends ToastOptions {
  /** A button in the toast ("Undo", "Open"). Clicking it runs onClick and dismisses the toast. */
  action?: ToastAction
}

/**
 * Toasts for any component: `const toast = useToast(); toast.show('Draft saved.', { tone: 'ok' })`.
 * They appear in the shell's DpToastHost. motion.toast has no action button, so it is added here.
 */
export function useToast() {
  function show(text: string, options: ShowToastOptions = {}): ToastHandle {
    const { action, ...rest } = options
    const handle = toast(text, { dismissLabel: m().dismiss, ...rest })
    if (action && handle.el) {
      const button = document.createElement('button')
      button.type = 'button'
      button.className = 'dp-btn dp-btn--secondary dp-btn--sm dp-toast__action'
      button.textContent = action.label
      button.addEventListener('click', () => {
        action.onClick()
        handle.dismiss()
      })
      // Before the dismiss button, so the keyboard meets the action first.
      handle.el.insertBefore(button, handle.el.querySelector('.dp-toast__close'))
    }
    return handle
  }
  return { show }
}
