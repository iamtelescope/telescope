import { Icon, SegmentedRadioGroup } from '@gravity-ui/uikit'
import { Display, Moon, Sun } from '@gravity-ui/icons'

import { useThemeControl, type ThemePreference } from '../theme'
import styles from './AppearanceSettings.module.css'

const OPTIONS: { value: ThemePreference; icon: typeof Sun; label: string }[] = [
    { value: 'system', icon: Display, label: 'System' },
    { value: 'light', icon: Sun, label: 'Light' },
    { value: 'dark', icon: Moon, label: 'Dark' },
]

export function AppearanceSettings() {
    const { preference, setPreference } = useThemeControl()

    return (
        <SegmentedRadioGroup<ThemePreference>
            value={preference}
            onUpdate={setPreference}
            qa="theme-selector"
            options={OPTIONS.map(({ value, icon, label }) => ({
                value,
                content: (
                    <span className={styles.option}>
                        <Icon data={icon} size={14} />
                        {label}
                    </span>
                ),
            }))}
        />
    )
}
