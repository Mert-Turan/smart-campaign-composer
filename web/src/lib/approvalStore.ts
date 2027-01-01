import { isCount, isRecord } from './audienceApi.ts'

/** What the marketer approved. It is used to look up the result, never to approve again. */
export interface Intent {
  id: string
  revision: number
  version: number
  messages: number
}

const KEY = 'approvals'

const isIntent = (value: unknown): value is Intent =>
  isRecord(value) && typeof value.id === 'string' && isCount(value.revision) && isCount(value.version) && isCount(value.messages)

/**
 * Remembers unanswered approvals of this tab across a reload. Browsers can refuse
 * storage. Then only the reminder is missing: the campaign itself shows what is stored.
 */
export function openApprovals(storage: () => Pick<Storage, 'getItem' | 'setItem' | 'removeItem'> = () => sessionStorage) {
  return {
    read(): Intent[] {
      try {
        const stored: unknown = JSON.parse(storage().getItem(KEY) ?? '[]')
        return Array.isArray(stored) ? stored.filter(isIntent) : []
      } catch {
        return []
      }
    },
    write(intents: Intent[]) {
      try {
        if (intents.length) storage().setItem(KEY, JSON.stringify(intents))
        else storage().removeItem(KEY)
      } catch {
        // See above.
      }
    },
  }
}
