import type { ReactNode } from 'react'
import { Flex, Text, ThemeProvider } from '@gravity-ui/uikit'

import { T } from './tokens'

interface AuthLayoutProps {
    /** Sits under the logo, in place of a page title. */
    heading: string
    children: ReactNode
}

/**
 * The frame every server-rendered auth page shares: brand gradient, centred
 * dark-glass card, wordmark and heading. Extracted so the five pages cannot
 * drift apart — they are generated from this one definition.
 *
 * Scoped to `theme="dark"` deliberately, not to follow the reader: the card is
 * dark glass on a deep teal gradient in every theme, so its text and controls have
 * to be the light set regardless of the OS preference.
 *
 * The mark is the dark-theme file in every theme, for the same reason.
 *
 * The wordmark used to be one flat namedlogo.png -- a leftover from before the
 * Gravity rebuild, in the old navy (#385DAB) and a generic bold sans, matching
 * neither the app's teal palette nor its Chakra Petch wordmark face. Icon +
 * live text now, styled exactly like AppShell's sidebar wordmark
 * (ui/src/app/AppShell.module.css), so the first screen a reader sees and the
 * one behind the login wall read as the same product.
 */
export function AuthLayout({ heading, children }: AuthLayoutProps) {
    return (
        <ThemeProvider theme="dark" scoped rootClassName="login-root">
            <Flex direction="column" alignItems="center" justifyContent="center" className="login-page">
                <div className="login-card">
                    <div className="login-wordmark">
                        <img src={`${T.base}/auth/assets/site-mark-dark.svg`} alt="" className="login-wordmark-icon" />
                        <span className="login-wordmark-text">Telescope</span>
                    </div>
                    <Text variant="header-1">{heading}</Text>
                    {children}
                </div>
            </Flex>
        </ThemeProvider>
    )
}
