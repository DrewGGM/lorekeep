import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'

import { createSession } from './api.ts'
import App from './App.tsx'
import './index.css'

// index.html always carries the root element.
const root = createRoot(document.getElementById('root') as HTMLElement)

// The session exists before the first render, so the screen never shows a
// world it has not loaded and StrictMode's double effects cannot open two.
createSession().then(
  (session) => {
    root.render(
      <StrictMode>
        <App session={session} />
      </StrictMode>,
    )
  },
  () => {
    root.render(<p className="error">The server could not start a session. Reload to try again.</p>)
  },
)
