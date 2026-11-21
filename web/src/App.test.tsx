import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import type { ServerEvent, SessionHandle } from './api.ts'
import App from './App.tsx'

declare global {
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const session: SessionHandle = {
  sessionId: 's1',
  token: 't1',
  state: {
    minute: 720,
    place: { id: 'relay_hall', name: 'Relay Hall' },
    characters: [{ id: 'maren', name: 'Maren Ostry' }],
    carried: [],
    visible_items: [],
  },
}

const hostile = '<script>window.pwned = true</script><img src=x onerror="window.pwned = true">'

let container: HTMLDivElement
let root: Root

beforeEach(() => {
  container = document.createElement('div')
  document.body.append(container)
  root = createRoot(container)
})

afterEach(() => {
  act(() => {
    root.unmount()
  })
  container.remove()
  vi.unstubAllGlobals()
})

function streamOf(events: ServerEvent[]): Response {
  const body = events.map((e) => `event: ${e.event}\ndata: ${JSON.stringify(e.data)}\n\n`).join('')
  return new Response(body, { headers: { 'Content-Type': 'text/event-stream' } })
}

// playTurn renders the screen, says hello to Maren and waits until the
// stream answered by fetch has been read to the end.
async function playTurn(events: ServerEvent[]): Promise<void> {
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(streamOf(events))))
  act(() => {
    root.render(<App session={session} />)
  })
  const textarea = container.querySelector('textarea') as HTMLTextAreaElement
  await act(async () => {
    // Through the prototype setter, as typing does, so React sees a change.
    Reflect.set(HTMLTextAreaElement.prototype, 'value', 'hello', textarea)
    textarea.dispatchEvent(new Event('input', { bubbles: true }))
    await Promise.resolve()
  })
  await act(async () => {
    container.querySelector('form')?.requestSubmit()
    await vi.waitFor(() => {
      expect(container.querySelector('li')?.dataset.status).not.toBe('streaming')
    })
  })
}

const done: ServerEvent = {
  event: 'done',
  data: { turn_id: 't', prompt_tokens: 1, completion_tokens: 1, ttft_ms: 1, total_ms: 1 },
}

it('renders markup in the speech as text without creating an element', async () => {
  await playTurn([
    { event: 'decision', data: { applied: [], rejected: [] } },
    { event: 'speech.delta', data: { text: hostile } },
    done,
  ])
  expect(container.querySelector('.speech')?.textContent).toBe(hostile)
  expect(container.querySelector('script, img')).toBeNull()
})

it('shows the decision as a system line apart from the speech', async () => {
  await playTurn([
    { event: 'decision', data: { applied: [{ type: 'end_conversation' }], rejected: [] } },
    { event: 'speech.delta', data: { text: 'Good tide.' } },
    done,
  ])
  expect(container.querySelector('.system')?.textContent).toBe('Applied: end_conversation')
  expect(container.querySelector('.speech')?.textContent).toBe('Good tide.')
})
