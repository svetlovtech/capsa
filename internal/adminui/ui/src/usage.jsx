import { Fragment } from 'react'
import { ROLE, calls, list, money, noUsage, priced, roles, table, texts, tokens, unpriced, usd } from './usage-rows.js'

// codes joins one to three settings, each in the mono face, as a sentence reads them.
const codes = (parts) =>
  parts.map((p, i) => (
    <Fragment key={p}>
      {i > 0 && (i === parts.length - 1 ? ' and ' : ', ')}
      <code>{p}</code>
    </Fragment>
  ))

// «Use of the models», the block of System — State under «Latency by tool»: what the
// embeddings endpoint and the reranker were asked, today and over the days asked, with an
// estimate in USD where the operator named a price. The calls, the texts and the tokens are
// the provider's own, as the route answers them; the dollars alone are an estimate, and the
// console writes no setting.
export default function UseOfModels({ view, status, updated }) {
  const rows = table(view, status)
  if (rows.length === 0) {
    return <p className="state">No embeddings provider and no reranker is configured, and no model was asked in these {view.days} days. Updated {updated}.</p>
  }

  const absent = unpriced(view, rows)
  const withPrice = roles(rows).filter((role) => priced(view, role))
  const silent = noUsage(view)

  const figures = () => (
    <>
      <th scope="col" className="num">
        Calls
      </th>
      <th scope="col" className="num">
        Texts
      </th>
      <th scope="col" className="num">
        Tokens
      </th>
      <th scope="col" className="num">
        Estimate, USD
      </th>
    </>
  )
  const sums = (s) => (
    <>
      <td className="num">{calls(s)}</td>
      <td className="num">{texts(s)}</td>
      <td className="num">{tokens(s)}</td>
      <td className="num">{usd(s.usd)}</td>
    </>
  )

  return (
    <>
      <div className="table-wrap">
        <table className="table usage-table">
          <thead>
            <tr>
              <th scope="col" rowSpan={2}>
                Use
              </th>
              <th scope="colgroup" colSpan={4}>
                Today
              </th>
              <th scope="colgroup" colSpan={4}>
                Last {view.days} days
              </th>
            </tr>
            <tr>
              {figures()}
              {figures()}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={`${r.role}/${r.kind}`}>
                <th scope="row">
                  {r.name}
                  {r.lines.map((line) => (
                    <span key={line} className="usage-sub">
                      {line}
                    </span>
                  ))}
                </th>
                {sums(r.today)}
                {sums(r.period)}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="help">
        Every call to the embeddings endpoint and to the reranker as the provider&apos;s own answer reports it — the calls, the texts and the
        tokens; only the dollars are an estimate. The days are UTC, today among them.
        {silent > 0 && ` ${silent.toLocaleString('en-US')} ${silent === 1 ? 'call' : 'calls'} reported no usage and add no token.`}
        {view.rows_cut && ' The read reached its bound: older days may be left out.'} Updated {updated}.
      </p>
      {withPrice.length > 0 && (
        <p className="help">
          The estimate is the tokens at the operator&apos;s price: {list(withPrice.map((role) => `${ROLE[role].said} at $${money(view.prices[role])} a million tokens`))}.
        </p>
      )}
      {absent.length > 0 && (
        <p className="help">
          No price is set for {list(absent.map((role) => ROLE[role].said))}: {codes(absent.map((role) => ROLE[role].setting))} {absent.length === 1 ? 'is' : 'are'} the way, in USD per
          million tokens — the console writes no setting.
        </p>
      )}
    </>
  )
}
