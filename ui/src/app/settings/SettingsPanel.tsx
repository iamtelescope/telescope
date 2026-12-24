import { Settings } from '@gravity-ui/navigation'
import { CircleInfo, ClockArrowRotateLeft, Key, Palette, PlugConnection } from '@gravity-ui/icons'

import { AboutSettings } from './AboutSettings'
import { AppearanceSettings } from './AppearanceSettings'
import { ApiKeysSettings } from './ApiKeysSettings'
import { McpConnectionsSettings } from './McpConnectionsSettings'
import { SecurityLogSettings } from './SecurityLogSettings'
import styles from './SettingsPanel.module.css'

interface SettingsPanelProps {
    onClose: () => void
}

// Content of the slide-out panel opened from the Settings item in the aside
// menu. Settings provides the page menu, search and section layout; each page
// below owns its own data.
export function SettingsPanel({ onClose }: SettingsPanelProps) {
    return (
        <div className={styles.panel}>
            <Settings title="Settings" onClose={onClose} initialPage="appearance">
                <Settings.Page id="appearance" title="Appearance" icon={{ data: Palette }}>
                    <Settings.Section title="Appearance">
                        <Settings.Item title="Theme">
                            <AppearanceSettings />
                        </Settings.Item>
                    </Settings.Section>
                </Settings.Page>

                <Settings.Page id="api-keys" title="API tokens" icon={{ data: Key }}>
                    <Settings.Section title="API tokens">
                        <Settings.Item title="" renderTitleComponent={() => null}>
                            <ApiKeysSettings />
                        </Settings.Item>
                    </Settings.Section>
                </Settings.Page>

                <Settings.Page id="mcp-connections" title="MCP connections" icon={{ data: PlugConnection }}>
                    <Settings.Section title="MCP connections">
                        <Settings.Item title="" renderTitleComponent={() => null}>
                            <McpConnectionsSettings />
                        </Settings.Item>
                    </Settings.Section>
                </Settings.Page>

                <Settings.Page id="security-log" title="Security log" icon={{ data: ClockArrowRotateLeft }}>
                    <Settings.Section title="Security log">
                        <Settings.Item title="" renderTitleComponent={() => null}>
                            <SecurityLogSettings onNavigate={onClose} />
                        </Settings.Item>
                    </Settings.Section>
                </Settings.Page>

                <Settings.Page id="about" title="About" icon={{ data: CircleInfo }}>
                    <Settings.Section title="About">
                        <Settings.Item title="" renderTitleComponent={() => null}>
                            <AboutSettings />
                        </Settings.Item>
                    </Settings.Section>
                </Settings.Page>
            </Settings>
        </div>
    )
}
