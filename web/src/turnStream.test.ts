import { describe, expect, it } from 'vitest'

import type { ServerEvent, VisibleState } from './api.ts'
import { finish, reduce, startTurn, type TurnView } from './turnStream.ts'

const scene: VisibleState = {
  minute: 730,
  place: { id: 'relay_hall', name: 'Relay Hall' },
  characters: [{ id: 'maren', name: 'Maren Ostry' }],
  carried: [],
  visible_items: [],
}

const fold = (events: ServerEvent[]): TurnView => events.reduce(reduce, startTurn)

describe('reduce', () => {
  it.each<{ name: string; event: ServerEvent; want: Partial<TurnView> }>([
    {
      name: 'decision with an applied action becomes a system line',
      event: { event: 'decision', data: { applied: [{ type: 'move_to', place_id: 'causeway_head' }], rejected: [] } },
      want: { system: ['Applied: move_to place_id causeway_head'], speech: '' },
    },
    {
      name: 'decision with a rejected action names its code and precondition',
      event: {
        event: 'decision',
        data: {
          applied: [],
          rejected: [{ action: { type: 'give_item', item_id: 'cord' }, code: 'PRECONDITION_FAILED', precondition: 'holds' }],
        },
      },
      want: { system: ['Rejected: give_item item_id cord, PRECONDITION_FAILED (holds)'] },
    },
    {
      name: 'decision rejected without an action says it was unreadable',
      event: { event: 'decision', data: { applied: [], rejected: [{ code: 'SCHEMA_INVALID' }] } },
      want: { system: ['Rejected: an unreadable decision, SCHEMA_INVALID'] },
    },
    {
      name: 'speech.delta appends to the speech',
      event: { event: 'speech.delta', data: { text: 'The tide' } },
      want: { speech: 'The tide' },
    },
    {
      name: 'speech.replace replaces the speech',
      event: { event: 'speech.replace', data: { text: 'Mind the cord.' } },
      want: { speech: 'Mind the cord.' },
    },
    {
      name: 'state carries the new scene',
      event: { event: 'state', data: scene },
      want: { scene },
    },
    {
      name: 'done finishes the turn',
      event: {
        event: 'done',
        data: { turn_id: 't', prompt_tokens: 1, completion_tokens: 1, ttft_ms: 1, total_ms: 1 },
      },
      want: { status: 'done', error: null },
    },
    {
      name: 'error fails the turn with the server message',
      event: { event: 'error', data: { error: { code: 'TURN_IN_PROGRESS', message: 'A turn is already running.' } } },
      want: { status: 'failed', error: 'A turn is already running.' },
    },
  ])('$name', ({ event, want }) => {
    expect(reduce(startTurn, event)).toMatchObject(want)
  })

  it('replace discards the fragments streamed before it', () => {
    const view = fold([
      { event: 'speech.delta', data: { text: 'bad ' } },
      { event: 'speech.delta', data: { text: 'words' } },
      { event: 'speech.replace', data: { text: 'clean' } },
    ])
    expect(view.speech).toBe('clean')
  })

  it('folds a full turn in stream order', () => {
    const view = fold([
      { event: 'decision', data: { applied: [{ type: 'end_conversation' }], rejected: [] } },
      { event: 'speech.delta', data: { text: 'The tide keeps ' } },
      { event: 'speech.delta', data: { text: 'its own hours.' } },
      { event: 'state', data: scene },
      {
        event: 'done',
        data: { turn_id: 't', prompt_tokens: 10, completion_tokens: 4, ttft_ms: 5, total_ms: 9 },
      },
    ])
    expect(view).toEqual<TurnView>({
      status: 'done',
      system: ['Applied: end_conversation'],
      speech: 'The tide keeps its own hours.',
      scene,
      error: null,
    })
  })

  it('keeps what streamed before an error mid-turn', () => {
    const view = fold([
      { event: 'decision', data: { applied: [{ type: 'end_conversation' }], rejected: [] } },
      { event: 'speech.delta', data: { text: 'The tide ' } },
      { event: 'error', data: { error: { code: 'INTERNAL_ERROR', message: 'Something went wrong.' } } },
    ])
    expect(view).toEqual<TurnView>({
      status: 'failed',
      system: ['Applied: end_conversation'],
      speech: 'The tide ',
      scene: null,
      error: 'Something went wrong.',
    })
  })
})

describe('finish', () => {
  it('fails a turn whose stream ended before done', () => {
    const view = finish(fold([{ event: 'speech.delta', data: { text: 'The tide ' } }]))
    expect(view).toMatchObject({ status: 'failed', speech: 'The tide ' })
  })

  it('leaves a finished turn unchanged', () => {
    const done = fold([
      {
        event: 'done',
        data: { turn_id: 't', prompt_tokens: 1, completion_tokens: 1, ttft_ms: 1, total_ms: 1 },
      },
    ])
    expect(finish(done)).toBe(done)
  })
})
