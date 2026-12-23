import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { RouterProvider } from 'react-router-dom'
import { Toaster, ToasterComponent, ToasterProvider } from '@gravity-ui/uikit'

import '@fontsource-variable/open-sans/wght.css'
import '@fontsource/chakra-petch/600.css'
import '@gravity-ui/uikit/styles/fonts.css'
import '@gravity-ui/uikit/styles/styles.css'
import './index.css'
import './explorer/highlight.css'

import { systemLimitGate } from './api/systemLimit'
import { BootstrapProvider } from './app/BootstrapProvider'
import { ErrorBoundary } from './app/ErrorBoundary'
import { ManagedConfirm } from './app/ManagedConfirm'
import { AppThemeProvider } from './app/theme'
import { router } from './app/routes'

const container = document.getElementById('app')
if (!container) {
    throw new Error('#app container is missing from index.html')
}

const toaster = new Toaster()

// One notice for a system guardrail refusal, whichever request met it: the
// gate holds the next ones back until this one closes.
systemLimitGate.subscribe((refusal) => {
    toaster.add({
        name: 'system-limit',
        title: 'Too many requests',
        content: refusal.message,
        theme: 'warning',
        autoHiding: 8000,
        onClose: () => systemLimitGate.dismissed(),
    })
})

createRoot(container).render(
    <StrictMode>
        <AppThemeProvider>
            <ToasterProvider toaster={toaster}>
                <ErrorBoundary>
                    <BootstrapProvider>
                        <RouterProvider router={router} />
                    </BootstrapProvider>
                </ErrorBoundary>
                <ToasterComponent />
                <ManagedConfirm />
            </ToasterProvider>
        </AppThemeProvider>
    </StrictMode>,
)
