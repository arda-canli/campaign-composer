import { describe, expect, it } from 'vitest'
import { crumbsFor } from './crumbs'

const ID = '0d3d2f1c-0000-4000-8000-000000000001'

describe('crumbsFor', () => {
  it('shows only the current page on the campaigns list and on System', () => {
    expect(crumbsFor('campaigns', {})).toEqual([{ label: 'Campaigns', current: true }])
    expect(crumbsFor('system', {})).toEqual([{ label: 'System', current: true }])
  })

  it('links back to the list from the create flow', () => {
    expect(crumbsFor('new', {})).toEqual([
      { label: 'Campaigns', to: { name: 'campaigns' } },
      { label: 'New campaign', current: true },
    ])
  })

  it('names the campaign by its short id until a screen knows its name', () => {
    expect(crumbsFor('review', { id: ID })).toEqual([
      { label: 'Campaigns', to: { name: 'campaigns' } },
      { label: 'Campaign 0d3d2f1c' },
      { label: 'Review', current: true },
    ])
    expect(crumbsFor('live', { id: ID }).at(-1)).toEqual({ label: 'Live send', current: true })
    expect(crumbsFor('report', { id: ID }).at(-1)).toEqual({ label: 'Report', current: true })
    expect(crumbsFor('approve', { id: ID }).at(-1)).toEqual({ label: 'Approve', current: true })
    expect(crumbsFor('compose', { id: ID }).at(-1)).toEqual({ label: 'Compose', current: true })
  })

  it('adds the message under the live screen', () => {
    expect(crumbsFor('message', { id: ID, mid: '9a8b7c6d-0000-4000-8000-0000000000aa' })).toEqual([
      { label: 'Campaigns', to: { name: 'campaigns' } },
      { label: 'Campaign 0d3d2f1c', to: { name: 'live', params: { id: ID } } },
      { label: 'Message 9a8b7c6d', current: true },
    ])
  })

  it('has nothing to show for a route it does not know', () => {
    expect(crumbsFor('landing', {})).toEqual([])
  })
})
