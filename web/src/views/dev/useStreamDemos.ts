// The state behind the gallery's stream section: one view per script, filled by a player. A
// composable so the gallery's own template (and its scoped styles) stays the one place the page
// is laid out. Both players stop with the page.
import { onBeforeUnmount, reactive, ref } from 'vue'
import { applyComposeEvent, applyLiveEvent, COMPOSE_SCRIPT, LIVE_SCRIPT, newComposeView, newLiveView, ScriptPlayer } from './streamScript'

export function useStreamDemos() {
  const compose = reactive(newComposeView())
  const live = reactive(newLiveView())
  const composeNote = ref('Press play: Claude reads the schema, counts, samples and writes.')
  const liveNote = ref('Press play: the server sends a snapshot every 250 ms to 2 s.')

  const composePlayer = new ScriptPlayer(
    COMPOSE_SCRIPT,
    (event) => {
      applyComposeEvent(compose, event)
      composeNote.value = event.type === 'step' ? `step · ${event.tool} · ${event.phase}` : event.type === 'draft' ? `draft · ${event.field} · ${Array.from(event.text).length} characters so far` : event.type
    },
    () => (composeNote.value = 'The run is over: every field has its final text.'),
  )
  const livePlayer = new ScriptPlayer(
    LIVE_SCRIPT,
    (event) => {
      applyLiveEvent(live, event)
      liveNote.value = `snapshot · ${event.channel} · ${event.sent.toLocaleString('en-US')} handled${event.paused ? ' · paused' : ''}${event.done ? ' · done' : ''}`
    },
    () => (liveNote.value = 'The send is over.'),
  )

  function playCompose(): void {
    Object.assign(compose, newComposeView())
    composePlayer.start()
  }
  function playLive(): void {
    Object.assign(live, newLiveView())
    livePlayer.start()
  }
  /** Stops both scripts and puts every component back. */
  function resetStreams(): void {
    composePlayer.stop()
    livePlayer.stop()
    Object.assign(compose, newComposeView())
    Object.assign(live, newLiveView())
    composeNote.value = 'Press play: Claude reads the schema, counts, samples and writes.'
    liveNote.value = 'Press play: the server sends a snapshot every 250 ms to 2 s.'
  }

  onBeforeUnmount(() => {
    composePlayer.stop()
    livePlayer.stop()
  })

  return { compose, live, composeNote, liveNote, playCompose, playLive, resetStreams }
}
