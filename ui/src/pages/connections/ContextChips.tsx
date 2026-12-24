import { Flex, Icon, Label, Text } from '@gravity-ui/uikit'
import { Funnel, FunnelXmark } from '@gravity-ui/icons'

import type { ContextFilterEdit } from './useContextFilter'
import styles from './ContextChips.module.css'

const picks = [
    { pick: 'included', icon: Funnel, theme: 'normal', verb: 'Include' },
    { pick: 'excluded', icon: FunnelXmark, theme: 'danger', verb: 'Exclude' },
] as const

/** The contexts picked in the table: they narrow the filter above them. */
export function ContextChips({ filter }: { filter: ContextFilterEdit }) {
    if (filter.included.length === 0 && filter.excluded.length === 0) {
        return null
    }
    return (
        <Flex gap="spacing-2" alignItems="center" wrap qa="context-chips">
            {filter.text.trim() !== '' && (
                <Text variant="code-1" color="secondary">
                    and
                </Text>
            )}
            {picks.map(({ pick, icon, theme, verb }) =>
                filter[pick].map((name) => (
                    <Label
                        key={`${pick} ${name}`}
                        size="s"
                        theme={theme}
                        type="close"
                        icon={<Icon data={icon} size={14} />}
                        title={`${verb} ${name}`}
                        closeButtonLabel={`Remove ${name}`}
                        onCloseClick={() => filter.toggle(pick, name)}
                        className={styles.chip}
                        qa={`context-chip-${pick}`}
                    >
                        {name}
                    </Label>
                )),
            )}
        </Flex>
    )
}
