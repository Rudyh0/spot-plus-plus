import type { Offer } from './types'

/** Colour of the label of a decision. */
export function offerPill(state: Offer['state']): string {
  if (state === 'approved') return 'pill-ok'
  if (state === 'waiting') return 'pill-accent'
  return state === 'not_fetched' || state === 'failed' ? 'pill-bad' : ''
}
