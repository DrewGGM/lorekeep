// The only interpreter of server events (CONTRIBUTING, TypeScript): each
// event of a turn's stream folds into a TurnView that components render.

import type { Action, Decision, ServerEvent, VisibleState } from './api.ts'

export type TurnStatus = 'streaming' | 'done' | 'failed'

/** What the screen shows of one turn. */
export interface TurnView {
  status: TurnStatus
  /** One line per applied or rejected action, kept apart from the speech. */
  system: string[]
  speech: string
  /** The visible state after the turn, once the `state` event arrived. */
  scene: VisibleState | null
  error: string | null
}

export const startTurn: TurnView = { status: 'streaming', system: [], speech: '', scene: null, error: null }

export function reduce(view: TurnView, event: ServerEvent): TurnView {
  switch (event.event) {
    case 'decision':
      return { ...view, system: decisionLines(event.data) }
    case 'speech.delta':
      return { ...view, speech: view.speech + event.data.text }
    case 'speech.replace':
      return { ...view, speech: event.data.text }
    case 'state':
      return { ...view, scene: event.data }
    case 'done':
      return { ...view, status: 'done' }
    case 'error':
      return { ...view, status: 'failed', error: event.data.error.message }
  }
}

/**
 * Closes the view when the connection ends: a stream that stopped before
 * `done` or `error`, or a request that never reached the server, is a failed
 * turn rather than one still running.
 */
export function finish(view: TurnView): TurnView {
  if (view.status !== 'streaming') {
    return view
  }
  return { ...view, status: 'failed', error: 'The connection to the server was lost.' }
}

function decisionLines(d: Decision): string[] {
  const applied = d.applied.map((a) => `Applied: ${describe(a)}`)
  const rejected = d.rejected.map((r) => {
    const what = r.action ? describe(r.action) : 'an unreadable decision'
    const why = r.precondition ? `${r.code} (${r.precondition})` : r.code
    return `Rejected: ${what}, ${why}`
  })
  return [...applied, ...rejected]
}

// describe spells an action as its type followed by the arguments the
// server set, in the order it sent them.
function describe(a: Action): string {
  const args = Object.entries(a)
    .filter(([key]) => key !== 'type')
    .map(([key, value]) => `${key} ${String(value)}`)
  return [a.type, ...args].join(' ')
}
