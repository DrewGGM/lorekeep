import { useState, type SubmitEvent } from 'react'

import { sendTurn, type EntityRef, type SessionHandle, type VisibleState } from './api.ts'
import { finish, reduce, startTurn, type TurnView } from './turnStream.ts'

// maxText is TurnRequest.text maxLength in api/openapi.yaml.
const maxText = 500
const minutesPerDay = 1440
const minutesPerHour = 60

interface TurnEntry {
  characterName: string
  text: string
  view: TurnView
}

/** The single screen: the scene, the conversation and the speech form. */
export default function App({ session }: { session: SessionHandle }) {
  const [turns, setTurns] = useState<TurnEntry[]>([])
  const scene = turns.findLast((t) => t.view.scene !== null)?.view.scene ?? session.state
  const busy = turns.at(-1)?.view.status === 'streaming'

  const updateLast = (step: (v: TurnView) => TurnView) => {
    setTurns((ts) => ts.map((t, i) => (i === ts.length - 1 ? { ...t, view: step(t.view) } : t)))
  }

  const speak = async (to: EntityRef, text: string) => {
    setTurns((ts) => [...ts, { characterName: to.name, text, view: startTurn }])
    try {
      await sendTurn(session, to.id, text, (ev) => {
        updateLast((v) => reduce(v, ev))
      })
    } catch {
      // A request that failed in transit is reported by finish below.
    }
    updateLast(finish)
  }

  return (
    <main>
      <Scene scene={scene} />
      <Log turns={turns} />
      <SpeechForm characters={scene.characters} busy={busy} onSpeak={(to, text) => void speak(to, text)} />
    </main>
  )
}

function Scene({ scene }: { scene: VisibleState }) {
  return (
    <header>
      <h1>{scene.place.name}</h1>
      <p>{clock(scene.minute)}</p>
      <p>Here: {scene.characters.map((c) => c.name).join(', ') || 'nobody'}</p>
    </header>
  )
}

function clock(minute: number): string {
  const day = Math.floor(minute / minutesPerDay) + 1
  const hh = String(Math.floor((minute % minutesPerDay) / minutesPerHour)).padStart(2, '0')
  const mm = String(minute % minutesPerHour).padStart(2, '0')
  return `Day ${String(day)}, ${hh}:${mm}`
}

// Log renders every string as a React text child, never as markup, so model
// output cannot create elements (TH-12).
function Log({ turns }: { turns: TurnEntry[] }) {
  return (
    <ol className="log">
      {turns.map((t, i) => (
        <li key={i} data-status={t.view.status}>
          <p className="player">
            You, to {t.characterName}: {t.text}
          </p>
          {t.view.system.map((line, j) => (
            <p key={j} className="system">
              {line}
            </p>
          ))}
          {t.view.speech && <p className="speech">{t.view.speech}</p>}
          {t.view.error && <p className="error">{t.view.error}</p>}
        </li>
      ))}
    </ol>
  )
}

interface SpeechFormProps {
  characters: EntityRef[]
  busy: boolean
  onSpeak: (to: EntityRef, text: string) => void
}

function SpeechForm({ characters, busy, onSpeak }: SpeechFormProps) {
  const [selected, setSelected] = useState('')
  const [draft, setDraft] = useState('')
  // A character who left is no longer offered; the first one present is.
  const target = characters.find((c) => c.id === selected) ?? characters.at(0)

  const submit = (e: SubmitEvent<HTMLFormElement>) => {
    e.preventDefault()
    if (target) {
      onSpeak(target, draft)
      setDraft('')
    }
  }

  return (
    <form onSubmit={submit}>
      <select aria-label="Character" value={target?.id ?? ''} onChange={(e) => { setSelected(e.target.value) }}>
        {characters.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
          </option>
        ))}
      </select>
      <textarea aria-label="What you say" maxLength={maxText} value={draft} onChange={(e) => { setDraft(e.target.value) }} />
      <span>
        {draft.length}/{maxText}
      </span>
      <button type="submit" disabled={busy || !target || draft.trim() === ''}>
        Speak
      </button>
    </form>
  )
}
