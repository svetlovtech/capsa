import { useEffect, useLayoutEffect, useRef } from 'react'
import { icon } from './icons.jsx'

// The shared pieces of every screen: the alert, the three states with a way
// forward, the dialog, the two panes and the view with its heading.

// Alert is one line of news, read at once. The tone is a word in the class;
// the colour never carries the meaning alone — the text does.
export function Alert({ tone = 'info', children }) {
  return (
    <div className={`alert alert-${tone}`} role="alert">
      {tone === 'info' ? icon('info') : icon('alert')}
      <div>{children}</div>
    </div>
  )
}

// Loading: what is waited for, named.
export function Loading({ what }) {
  return (
    <p className="state" role="status">
      <span className="spinner" aria-hidden="true" />
      Loading {what}…
    </p>
  )
}

// Failure: the API's detail with its status, and the way forward — a retry,
// or what the view puts beside it.
export function Failure({ error, onRetry, children }) {
  return (
    <div className="failure">
      <Alert tone="danger">
        <p>
          <strong>{error.status ? `capsa answered ${error.status}.` : 'capsa did not answer.'}</strong> {error.detail}
        </p>
        {children}
      </Alert>
      {onRetry && (
        <button type="button" className="btn btn-quiet" onClick={onRetry}>
          {icon('refresh')}Try again
        </button>
      )}
    </div>
  )
}

// Dialog asks one question. The browser's own dialog moves focus in, returns
// it to the trigger, and Escape is the cancel; the safe answer is focused.
export function Dialog({ title, onClose, children, actions }) {
  const ref = useRef(null)
  useLayoutEffect(() => {
    const el = ref.current
    const trigger = document.activeElement
    el.showModal()
    return () => {
      el.close()
      if (trigger instanceof HTMLElement && trigger.isConnected && !el.contains(trigger)) {
        trigger.focus({ preventScroll: true })
      }
    }
  }, [])
  return (
    <dialog
      ref={ref}
      className="dialog"
      aria-labelledby="dialog-title"
      onCancel={(event) => {
        event.preventDefault()
        onClose()
      }}
      onClick={(event) => {
        if (event.target === ref.current) onClose()
      }}
    >
      <div className="dialog-body">
        <h2 id="dialog-title">{title}</h2>
        {children}
      </div>
      <div className="dialog-actions">{actions}</div>
    </dialog>
  )
}

// Panes is the finding-aid layout: the list on the left, the document on the
// right. Every item takes min-width 0, so a wide table never widens the page.
export function Panes({ aside, children }) {
  return (
    <div className="panes">
      <aside className="pane-side">{aside}</aside>
      <div className="pane-main">{children}</div>
    </div>
  )
}

// View is one screen: its heading is the page's h1, and a render moves focus
// to it — a route change is announced. focus: false is a view whose first
// control takes the focus itself (the login form).
export function View({ title, children, focus = true, actions }) {
  const heading = useRef(null)
  useEffect(() => {
    if (focus) heading.current.focus()
  }, [title, focus])
  return (
    <section className="view" aria-labelledby="view-title">
      <header className="view-head">
        <h1 id="view-title" className="view-title" tabIndex={-1} ref={heading}>{title}</h1>
        {actions}
      </header>
      {children}
    </section>
  )
}
