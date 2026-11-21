// Client of the lorekeep HTTP API (api/openapi.yaml). It moves bytes and
// frames server-sent events; what an event means is decided in turnStream.ts.

export interface EntityRef {
  id: string
  name: string
}

export interface VisibleState {
  minute: number
  place: EntityRef
  characters: EntityRef[]
  carried: EntityRef[]
  visible_items: EntityRef[]
}

export interface Action {
  type: string
  place_id?: string
  item_id?: string
  to?: string
  target_id?: string
  lore_id?: string
  delta?: number
  block?: number
  blocks?: number
}

export interface RejectedAction {
  action?: Action
  code: string
  precondition?: string
}

export interface Decision {
  applied: Action[]
  rejected: RejectedAction[]
}

export interface ErrorEnvelope {
  error: { code: string; message: string; details?: Record<string, unknown> }
}

export interface TurnDone {
  turn_id: string
  prompt_tokens: number
  completion_tokens: number
  ttft_ms: number
  total_ms: number
}

/** One event of the turn stream, as the TurnEvent schema defines it. */
export type ServerEvent =
  | { event: 'decision'; data: Decision }
  | { event: 'speech.delta'; data: { text: string } }
  | { event: 'speech.replace'; data: { text: string } }
  | { event: 'state'; data: VisibleState }
  | { event: 'done'; data: TurnDone }
  | { event: 'error'; data: ErrorEnvelope }

/** A session on the server. The token exists only in memory: it is shown once and never stored. */
export interface SessionHandle {
  sessionId: string
  token: string
  state: VisibleState
}

interface CreateSessionResponse {
  session_id: string
  token: string
  state: VisibleState
}

export async function createSession(): Promise<SessionHandle> {
  const res = await fetch('/v1/sessions', { method: 'POST' })
  if (!res.ok) {
    throw new Error(`create session: HTTP ${String(res.status)}`)
  }
  const body = (await res.json()) as CreateSessionResponse
  return { sessionId: body.session_id, token: body.token, state: body.state }
}

/**
 * Sends one turn and calls onEvent for every event of its stream, in order.
 * A turn refused before streaming starts arrives as a single error event, so
 * the caller handles both failures the same way.
 */
export async function sendTurn(
  h: SessionHandle,
  characterId: string,
  text: string,
  onEvent: (e: ServerEvent) => void,
): Promise<void> {
  const res = await fetch(`/v1/sessions/${encodeURIComponent(h.sessionId)}/turns`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${h.token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ turn_id: crypto.randomUUID(), character_id: characterId, text }),
  })
  if (!res.ok || res.body === null) {
    onEvent({ event: 'error', data: (await res.json()) as ErrorEnvelope })
    return
  }
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
  let buffer = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) {
      return
    }
    buffer += value
    const frames = buffer.split('\n\n')
    buffer = frames.pop() ?? ''
    frames.map(parseFrame).forEach(onEvent)
  }
}

// parseFrame reads one frame as the server writes it: an `event:` line and
// a single `data:` line of compact JSON.
function parseFrame(frame: string): ServerEvent {
  let event = ''
  let data = ''
  for (const line of frame.split('\n')) {
    if (line.startsWith('event: ')) {
      event = line.slice('event: '.length)
    } else if (line.startsWith('data: ')) {
      data = line.slice('data: '.length)
    }
  }
  return { event, data: JSON.parse(data) as unknown } as ServerEvent
}
