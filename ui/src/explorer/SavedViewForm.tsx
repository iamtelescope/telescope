import { useState } from 'react'
import { Alert, Dialog, Flex, Select, Switch, Text, TextArea, TextInput } from '@gravity-ui/uikit'

import {
    createSavedView,
    updateSavedView,
    type SavedView,
    type SavedViewData,
    type SavedViewScope,
} from '@/api/savedViews'
import { unshownRefusals } from '@/api/refusal'
import { unmanageSavedView } from '@/api/unmanage'
import { canManageSavedViews, type Source } from '@/api/sources'
import { useNotify } from '@/app/useResponseToast'
import { ManagedAlert } from '@/components/common/ManagedAlert'

interface SavedViewFormProps {
    open: boolean
    onClose: () => void
    source: Source
    /** The view being edited, or null to create a new one. */
    view: SavedView | null
    data: SavedViewData
    onSaved: (view: SavedView) => void
    /** The view lost the label of the tool that managed it; the form stays open. */
    onUnmanaged: (view: SavedView) => void
}

export function SavedViewForm({ open, onClose, source, view, data, onSaved, onUnmanaged }: SavedViewFormProps) {
    const notify = useNotify()

    const [scope, setScope] = useState<SavedViewScope>(view?.scope ?? 'personal')
    const [name, setName] = useState(view?.name ?? '')
    const [description, setDescription] = useState(view?.description ?? '')
    const [shared, setShared] = useState(view?.shared ?? false)
    const [saving, setSaving] = useState(false)
    const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
    const [nonFieldError, setNonFieldError] = useState('')

    // Only manage_saved_views on the source creates views that everyone on it sees.
    const scopeOptions = canManageSavedViews(source)
        ? [
              { value: 'personal', content: 'Personal' },
              { value: 'source', content: 'Source' },
          ]
        : [{ value: 'personal', content: 'Personal' }]

    const submit = async () => {
        setSaving(true)
        setFieldErrors({})
        setNonFieldError('')

        const payload = {
            scope,
            name,
            description,
            shared,
            // Editing keeps the view's stored state: the form renames and
            // re-scopes a view, it does not re-capture the current controls.
            // "Save" on the views menu is what overwrites the state.
            data: view ? view.data : data,
        }

        const response = view
            ? await updateSavedView(source.slug, view.slug, payload)
            : await createSavedView(source.slug, payload)
        setSaving(false)

        if (response.aborted) {
            return
        }
        if (!response.result) {
            setNonFieldError(response.errors.join('; ') || 'Failed to save view')
            return
        }
        if (!response.validation.result) {
            setFieldErrors(response.validation.fields)
            setNonFieldError(unshownRefusals(response.validation, ['name', 'description']).join('; '))
            return
        }
        if (response.data) {
            notify(view ? 'View updated' : 'View created')
            onSaved(response.data)
            onClose()
        }
    }

    return (
        <Dialog open={open} onOpenChange={(next) => !next && onClose()} maxWidth="m" fullWidth>
            <Dialog.Header caption={view ? 'Update view' : 'Create new view'} />
            <Dialog.Body>
                <Flex direction="column" gap="spacing-4">
                    <ManagedAlert
                        manager={view?.manager}
                        what="view"
                        unmanage={
                            view
                                ? {
                                      call: () => unmanageSavedView(source.slug, view.slug),
                                      done: () => onUnmanaged({ ...view, manager: undefined }),
                                  }
                                : undefined
                        }
                    />
                    <Flex direction="column" gap="spacing-1">
                        <Text variant="subheader-1">Scope</Text>
                        <Select
                            value={[scope]}
                            onUpdate={(next) => setScope(next[0] as SavedViewScope)}
                            options={scopeOptions}
                            width="max"
                            disabled={scopeOptions.length === 1}
                            qa="saved-view-scope"
                        />
                        <Text variant="body-1" color="secondary">
                            Views with source scope are available to anyone who has access to this source.
                        </Text>
                    </Flex>

                    <Flex direction="column" gap="spacing-1">
                        <Text variant="subheader-1">Name</Text>
                        <TextInput
                            value={name}
                            onUpdate={setName}
                            validationState={fieldErrors.name ? 'invalid' : undefined}
                            errorMessage={fieldErrors.name}
                            qa="saved-view-name"
                        />
                    </Flex>

                    <Flex direction="column" gap="spacing-1">
                        <Text variant="subheader-1">Description</Text>
                        <TextArea
                            value={description}
                            onUpdate={setDescription}
                            rows={6}
                            validationState={fieldErrors.description ? 'invalid' : undefined}
                            errorMessage={fieldErrors.description}
                            qa="saved-view-description"
                        />
                    </Flex>

                    {/* Source-scoped views are visible to everyone with access
                        already, so sharing is meaningless there. */}
                    {scope !== 'source' && (
                        <Flex direction="column" gap="spacing-1">
                            <Switch checked={shared} onUpdate={setShared} qa="saved-view-shared">
                                Shared
                            </Switch>
                            <Text variant="body-1" color="secondary">
                                Shared views can be used by other source users.
                            </Text>
                        </Flex>
                    )}

                    {nonFieldError && <Alert theme="danger" title="Validation failed" message={nonFieldError} />}
                </Flex>
            </Dialog.Body>
            <Dialog.Footer
                onClickButtonCancel={onClose}
                onClickButtonApply={() => void submit()}
                textButtonApply={view ? 'Save' : 'Create'}
                textButtonCancel="Cancel"
                loading={saving}
                propsButtonApply={{ qa: 'saved-view-submit' }}
            />
        </Dialog>
    )
}
