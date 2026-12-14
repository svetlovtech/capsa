// The Board's table: the same cards as rows. It reads nothing of its own — the Board's read
// draws it and the page's poll keeps it current — and is a list to scan and to sort when the
// lanes are long: a row a card, every head a sort, the lane chips and the find among the rows
// the page holds. What a row does is what its card does: the reader by the title, by Enter or by
// a click on the row; the same menu of the same actions; the same dialogs. A drag and a rank
// have no counterpart here: a transition is made through the actions. Nothing is animated, and
// every string of the API is a text node. The rules are board-table.js's; none lives here.
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Link } from './router.jsx'
import { browseTo } from './reader.jsx'
import { When } from './ui.jsx'
import { ACTION, LANES, RAIL, REASON, actionsOf, count, cutMiddle, initialOf, keyOf, laneOf, leaseWords, short } from './board-data.js'
import { ALL, FILTERS, HEADS, ariaSort, counted, laneLabel, nextSort, opensMenu, queryOf, rowsOf, searchOf, stampOf, tally, waitsOf } from './board-table.js'
import './board-table.css'

// useQuery is the table's state in the address, as Pulse's ?day= is (router.jsx: a query after
// a route is that screen's filter): read when the screen opens, written in place at every change
// — no history row — and read again on Back.
export function useQuery() {
  const [state, setState] = useState(() => queryOf(window.location.search))
  useEffect(() => {
    const onPop = () => setState(queryOf(window.location.search))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  const set = (patch) => {
    const next = { ...state, ...patch }
    const search = searchOf(next)
    window.history.replaceState(null, '', `${window.location.pathname}${search ? `?${search}` : ''}${window.location.hash}`)
    setState(next)
  }
  return [state, set]
}

// ViewControl is the Board's head: the kanban or the table, one of the two pressed.
export function ViewControl({ view, onView }) {
  return (
    <div className="board-view" role="group" aria-label="The view">
      <button type="button" className="board-view-item" aria-pressed={view !== 'table'} onClick={() => onView({ view: 'board' })}>
        Board
      </button>
      <button type="button" className="board-view-item" aria-pressed={view === 'table'} onClick={() => onView({ view: 'table' })}>
        Table
      </button>
    </div>
  )
}

// BoardTable is the Board's second view. board is what the Board draws — every bundle merged,
// or the bundle filtered for —; query and onQuery are the address; writable says whether the
// session stores in a card's bundle (no menu where it may not); moving says whether a write on
// the card is in flight; onChoose is the Board's — the same dialogs and transitions; onMore
// reads the lanes again past their page; stuck is the lanes whose page is the server's largest
// — read back shorter than its ask — which get no button but a line with the catalogue's way;
// catalogue is the rail's way to every task; handle takes focusRow(key), the Board's way back
// to a card after a write.
export default function BoardTable({ board, query, onQuery, bundleChip = false, keysId, sortId, writable, moving, onChoose, onMore, catalogue, handle, stuck = [] }) {
  const root = useRef(null)
  const base = useId()
  const rows = useMemo(() => rowsOf(board, query), [board, query])
  // moreLanes is the lanes on the page that say more and can still grow: under a chip, that one
  // alone. Closed is not among them — the table lists what its rail holds, and the catalogue is
  // the way to the whole lane, as on the rail. capped is the lanes here that say more and were
  // cut by the server (stuck): their line stands where the button would.
  const here = (lane) => lane !== ALL && lane !== 'closed' && (query.lane === ALL || query.lane === lane) && laneOf(board, lane).more
  const moreLanes = FILTERS.filter((lane) => here(lane) && !stuck.includes(lane))
  const capped = FILTERS.filter((lane) => here(lane) && stuck.includes(lane))
  const closedBeyond = counted(board, 'closed') > RAIL

  useEffect(() => {
    handle.current = {
      // focusRow puts the focus on a card's menu, as the kanban does after a write; a card the
      // rows no longer hold leaves it on the table.
      focusRow(key) {
        const el = root.current
        if (!el) return
        const summary = el.querySelector(`tbody > tr[data-key="${CSS.escape(key)}"] details > summary`)
        if (summary) summary.focus()
        else el.focus()
      },
    }
    return () => {
      handle.current = null
    }
  })

  // open is the reader, by the card's own title: the link's click, so the leave guard is asked.
  const open = (tr) => tr.querySelector('a.board-row-title')?.click()

  // A click on a row opens the reader; a click on a link, a button or a menu of the row is
  // their own.
  function onRowClick(event) {
    if (event.target !== event.currentTarget && event.target.closest('a, button, summary, input, select, textarea, label')) return
    open(event.currentTarget)
  }

  // On the row itself the arrows move between rows and Enter opens the reader; a key on a
  // control of the row is the control's.
  function onRowKey(event) {
    if (event.target !== event.currentTarget) return
    const trs = [...root.current.querySelectorAll('tbody > tr')]
    const at = trs.indexOf(event.currentTarget)
    let to = null
    if (event.key === 'ArrowDown') to = trs[at + 1]
    else if (event.key === 'ArrowUp') to = trs[at - 1]
    else if (event.key === 'Home') to = trs[0]
    else if (event.key === 'End') to = trs[trs.length - 1]
    else if (event.key === 'Enter') open(event.currentTarget)
    else return
    event.preventDefault()
    to?.focus()
  }

  const close = (d) => {
    d.open = false
    d.querySelector('summary')?.focus()
  }

  // The «⋯» takes Enter and the menu key as a card's does: the menu opens on its first action.
  // Enter on an action is the button's own: its keydown bubbles to the menu and is left alone
  // (opensMenu). The arrows walk the rows' menus, for a reorder and a transition by the arrow
  // are the kanban's.
  function onMenuKey(event) {
    const d = event.currentTarget
    if (event.key === 'Escape') {
      event.preventDefault()
      close(d)
      return
    }
    if (opensMenu(event.key, event.target === d.querySelector('summary'))) {
      event.preventDefault()
      d.open = true
      d.querySelector('button')?.focus()
      return
    }
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
    event.preventDefault()
    const menus = [...root.current.querySelectorAll('tbody details > summary')]
    menus[menus.indexOf(event.target) + (event.key === 'ArrowDown' ? 1 : -1)]?.focus()
  }

  return (
    <>
      <div className="board-table-bar">
        <div className="board-lanes" role="group" aria-label="Lane">
          {FILTERS.map((lane) => (
            <button key={lane} type="button" className="board-lane" aria-pressed={query.lane === lane} onClick={() => onQuery({ lane })}>
              {laneLabel(lane)} <span className="num">{count(counted(board, lane))}</span>
            </button>
          ))}
        </div>
        <p className="board-find">
          <label htmlFor={`${base}-find`}>Find</label>
          <input id={`${base}-find`} type="search" placeholder="A title or a path" autoComplete="off" value={query.find} onChange={(event) => onQuery({ find: event.target.value })} />
        </p>
      </div>
      {rows.length === 0 ? (
        // The empty line stands where the table was, as focusable as the table's wrap: after
        // a write leaves no row — the task completed under a chip that held it alone — the
        // focus goes to it, and stays on the page.
        <p className="state" ref={root} tabIndex={-1}>
          No row matches.{' '}
          <button type="button" className="btn btn-quiet btn-sm" onClick={() => onQuery({ lane: ALL, find: '' })}>
            Clear
          </button>
        </p>
      ) : (
        <div className="table-wrap board-table-wrap" ref={root} tabIndex={-1}>
          <table className="table board-table" aria-label="The board as a table">
            <thead>
              <tr>
                {HEADS.map((h) => (
                  <th key={h.key} scope="col" aria-sort={ariaSort(query, h.key)}>
                    <button type="button" className="board-sort" aria-describedby={sortId} onClick={() => onQuery(nextSort(query, h.key))}>
                      {h.label}
                    </button>
                  </th>
                ))}
                <th scope="col">
                  <span className="board-vh">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map(({ card, lane }, at) => {
                const lease = leaseWords(card)
                const waits = waitsOf(card)
                const title = card.title || card.path
                const stamp = stampOf(card)
                const described = waits.length > 0 ? `${base}-${at}` : undefined
                return (
                  <tr key={keyOf(card)} data-key={keyOf(card)} tabIndex={0} aria-busy={moving(card)} aria-describedby={described} onClick={onRowClick} onKeyDown={onRowKey}>
                    <td className="board-row-task" data-label="Task">
                      <Link to={browseTo(card.bundle, card.path)} className="board-row-title">
                        {title}
                      </Link>
                      <span className="board-row-path mono" title={card.path}>
                        {cutMiddle(card.path)}
                      </span>
                      {bundleChip && <span className="chip card-bundle">{card.bundle}</span>}
                      {card.next && (
                        <span className="chip chip-ok">
                          Next<span className="board-vh"> for task_claim</span>
                        </span>
                      )}
                      {described && (
                        <span id={described} className="board-vh">
                          Waits for {waits.join(', ')}
                        </span>
                      )}
                    </td>
                    <td className="board-row-lane" data-label="Lane">
                      {LANES[lane].label}
                      {card.reason ? <span className="board-row-reason">{REASON[card.reason] ?? card.reason}</span> : lane === 'closed' ? <span className="board-row-reason">{card.status}</span> : null}
                    </td>
                    <td className="board-row-waits" data-label="Waits for" title={waits.length > 0 ? `Waits for ${waits.join(', ')}` : undefined}>
                      <span className="num">{count(waits.length)}</span>
                    </td>
                    <td className="board-row-holder" data-label="Holder">
                      {lease ? (
                        <>
                          <span className="card-holder">
                            <span className="roundel" aria-hidden="true">
                              {initialOf(lease.holder)}
                            </span>
                            {lease.holder}
                            {short(lease.session) && <span className="card-session">{short(lease.session)}</span>}
                          </span>
                          {lease.times.map((t) => (
                            <time key={t.stamp} className={`card-time${t.tone ? ` is-${t.tone}` : ''}`} dateTime={t.at}>
                              {t.text}
                            </time>
                          ))}
                        </>
                      ) : (
                        '—'
                      )}
                    </td>
                    <td className="board-row-updated" data-label="Updated">
                      {stamp ? <When at={stamp} /> : '—'}
                    </td>
                    <td className="board-row-menu">
                      {writable(card) && (
                        <details
                          className="card-menu board-row-actions"
                          onFocusOut={(event) => {
                            if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false
                          }}
                          onKeyDown={onMenuKey}
                        >
                          <summary className="card-menu-btn" aria-label={`Actions for ${title}`} aria-describedby={keysId}>
                            <span aria-hidden="true">⋯</span>
                          </summary>
                          <div className="card-menu-items">
                            {actionsOf(card).map((action) => (
                              <button
                                key={action}
                                type="button"
                                className="btn"
                                onClick={(event) => {
                                  close(event.currentTarget.closest('details'))
                                  onChoose(card, action)
                                }}
                              >
                                {ACTION[action].label}
                              </button>
                            ))}
                          </div>
                        </details>
                      )}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
      <p className="board-tally">
        {tally(board, rows, query)}
        {moreLanes.map((lane) => (
          <span key={lane}>
            {' '}
            <button type="button" className="btn btn-quiet btn-sm" onClick={() => onMore(lane)}>
              Show more of {LANES[lane].label}: first {count(laneOf(board, lane).cards.length)} of {count(counted(board, lane))}
            </button>
            .
          </span>
        ))}
        {capped.map((lane) => (
          <span key={lane}>
            {' '}
            {LANES[lane].label}: the first {count(laneOf(board, lane).cards.length)} of {count(counted(board, lane))} — the most one page holds on the server.{' '}
            <Link to={catalogue}>Every task in the catalogue</Link>.
          </span>
        ))}
        {closedBeyond && (
          <span>
            {' '}
            Closed: the newest {count(Math.min(laneOf(board, 'closed').cards.length, RAIL))} of {count(counted(board, 'closed'))}. <Link to={catalogue}>Every task in the catalogue</Link>.
          </span>
        )}
      </p>
    </>
  )
}
