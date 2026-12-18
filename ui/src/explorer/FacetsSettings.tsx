import { useRef, useState, type ReactNode } from 'react'
import { Button, Flex, Icon, Popup, SegmentedRadioGroup, Text } from '@gravity-ui/uikit'
import { ChevronsCollapseVertical, Gear } from '@gravity-ui/icons'

import type { FacetSearchMode } from './facets'
import styles from './FacetsPanel.module.css'

interface SearchModeProps {
    searchMode: FacetSearchMode
    onSearchModeChange: (mode: FacetSearchMode) => void
}

const hints: Record<FacetSearchMode, string> = {
    contains: 'The search of a facet finds the values that contain the text.',
    like: 'The search of a facet is a pattern for the whole value, as FlyQL ilike: % is any text, _ is one character.',
}

function SearchModeSetting({ searchMode, onSearchModeChange }: SearchModeProps) {
    return (
        <Flex direction="column" gap="spacing-2">
            <Text variant="subheader-1">Value search</Text>
            <SegmentedRadioGroup
                size="m"
                width="max"
                value={searchMode}
                onUpdate={onSearchModeChange}
                qa="explorer-facets-search-mode"
            >
                <SegmentedRadioGroup.Option value="contains">Contains</SegmentedRadioGroup.Option>
                <SegmentedRadioGroup.Option value="like">Like</SegmentedRadioGroup.Option>
            </SegmentedRadioGroup>
            <Text variant="body-1" color="secondary">
                {hints[searchMode]}
            </Text>
        </Flex>
    )
}

interface FacetsToolsProps extends SearchModeProps {
    /** Closes every facet of the panel. */
    onCloseAll: () => void
    /** The button of the diagnostics. */
    diagnostics?: ReactNode
}

/** The controls at the right of the panel's top row. */
export function FacetsTools({ searchMode, onSearchModeChange, onCloseAll, diagnostics }: FacetsToolsProps) {
    const [settings, setSettings] = useState(false)
    const gear = useRef<HTMLButtonElement>(null)
    return (
        <>
            <Flex alignItems="center" gap="spacing-1">
                <Button
                    view="flat-secondary"
                    size="s"
                    onClick={onCloseAll}
                    title="Close all facets"
                    aria-label="Close all facets"
                    qa="explorer-facets-close-all"
                >
                    <Icon data={ChevronsCollapseVertical} size={16} />
                </Button>
                <Button
                    ref={gear}
                    view="flat-secondary"
                    size="s"
                    selected={settings}
                    onClick={() => setSettings(!settings)}
                    title="Facets settings"
                    aria-label="Facets settings"
                    qa="explorer-facets-settings"
                >
                    <Icon data={Gear} size={16} />
                </Button>
                {diagnostics}
            </Flex>
            <Popup
                open={settings}
                anchorElement={gear.current}
                placement="bottom-start"
                offset={4}
                onOpenChange={setSettings}
            >
                <div className={styles.settings}>
                    <SearchModeSetting searchMode={searchMode} onSearchModeChange={onSearchModeChange} />
                </div>
            </Popup>
        </>
    )
}
