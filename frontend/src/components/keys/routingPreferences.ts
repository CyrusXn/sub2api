import type { KeyRouting } from '@/types'
import type Icon from '@/components/icons/Icon.vue'

type Preference = Extract<KeyRouting, { mode: 'smart' }>['preference']

export const routingPreferences = {
  economy: {
    icon: 'coinStack',
    text: 'text-amber-800 dark:text-amber-300',
    tint: 'bg-amber-50 dark:bg-amber-400/10',
    emblem: 'from-amber-400 to-orange-600',
    selected: 'border-amber-500 ring-amber-500',
    hover: 'hover:border-amber-400 dark:hover:border-amber-400',
  },
  balanced: {
    icon: 'scale',
    text: 'text-indigo-700 dark:text-indigo-300',
    tint: 'bg-indigo-50 dark:bg-indigo-400/10',
    emblem: 'from-indigo-400 to-violet-600',
    selected: 'border-indigo-500 ring-indigo-500',
    hover: 'hover:border-indigo-400 dark:hover:border-indigo-400',
  },
  fast: {
    icon: 'gauge',
    text: 'text-sky-700 dark:text-sky-300',
    tint: 'bg-sky-50 dark:bg-sky-400/10',
    emblem: 'from-sky-400 to-blue-600',
    selected: 'border-sky-500 ring-sky-500',
    hover: 'hover:border-sky-400 dark:hover:border-sky-400',
  },
} as const satisfies Record<Preference, { icon: InstanceType<typeof Icon>['$props']['name'] } & Record<string, string>>
