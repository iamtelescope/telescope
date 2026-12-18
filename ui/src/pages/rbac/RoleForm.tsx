import { useState, type FormEvent } from 'react'
import { Alert, Button, Card, Flex, Select, Text, TextArea, TextInput } from '@gravity-ui/uikit'
import { Check, Xmark } from '@gravity-ui/icons'

import type { UIResponse } from '@/api/http'
import {
    bindingCountText,
    choiceReason,
    formPermissions,
    lockedPermissions,
    permissionChange,
    unknownPermissions,
} from '@/api/roleForm'
import {
    getRolePermissions,
    type PermissionChoice,
    type Role,
    type RoleInput,
    type RoleKind,
    type RolePermissions,
} from '@/api/roles'
import { slugError, slugify } from '@/api/slug'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useResponseToast } from '@/app/useResponseToast'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { SubmitButton } from '@/components/common/SubmitButton'
import { FormField } from '@/components/form/FormField'
import { usePageLoading } from '@/components/layout/Page'
import { RoleKindLabel, ROLE_KIND_OPTIONS } from '@/components/rbac/RoleKindLabel'
import { optionText } from '@/components/form/optionText'
import { PermissionTable, permissionRows } from './PermissionTable'

const NAME_MAX = 64
const DESCRIPTION_MAX = 512

interface RoleFormProps {
    /** Present when changing a role: kind and slug are shown, fixed. */
    editing?: { slug: string; bindingCount: number }
    initial: Omit<RoleInput, 'slug'> & { slug?: string }
    submitText: string
    onSubmit: (input: RoleInput) => Promise<UIResponse<Role>>
    onSuccess: (role: Role) => void
    onCancel: () => void
}

// Shared by create, duplicate and change. What the caller may put in comes
// from the server per kind; validation comes back on validation.fields and is
// shown on the field.
export function RoleForm({ editing, initial, submitText, onSubmit, onSuccess, onCancel }: RoleFormProps) {
    const toast = useResponseToast()
    const [kind, setKind] = useState<RoleKind>(initial.kind)
    const [name, setName] = useState(initial.name)
    const [slug, setSlug] = useState(initial.slug ?? '')
    const [slugTouched, setSlugTouched] = useState(editing !== undefined || Boolean(initial.slug))
    const [description, setDescription] = useState(initial.description)
    const [chosen, setChosen] = useState<string[]>(initial.permissions)
    const [catalog, setCatalog] = useState<RolePermissions | null>(null)
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [submitting, setSubmitting] = useState(false)
    const [confirmSave, setConfirmSave] = useState(false)
    usePageLoading(submitting || catalog === null)

    useAbortableEffect(
        (signal) => {
            setCatalog(null)
            void getRolePermissions(kind, signal).then((r) => {
                if (!r.aborted) {
                    setCatalog(r.result && r.data ? r.data : null)
                }
            })
        },
        [kind],
    )

    const names = catalog?.permissions.map((p) => p.name) ?? []
    const permissions = formPermissions(kind, chosen, names)
    const unknown = unknownPermissions(permissions, names)
    const locked = lockedPermissions(kind)
    const formatError = editing ? '' : slugError(slug)
    const change = permissionChange(initial.permissions, permissions)
    const touchesHolders =
        editing !== undefined && editing.bindingCount > 0 && change.added.length + change.removed.length > 0

    const changeName = (next: string) => {
        setName(next)
        if (!slugTouched) {
            setSlug(slugify(next))
        }
    }

    const submit = async () => {
        setConfirmSave(false)
        setErrors({})
        setSubmitting(true)
        const response = await onSubmit({
            kind,
            slug: slug.trim(),
            name: name.trim(),
            description: description.trim(),
            permissions,
        })
        setSubmitting(false)
        if (response.result && !response.validation.result) {
            setErrors(response.validation.fields)
            toast(response, ['kind', 'name', 'slug', 'description', 'permissions'])
            return
        }
        toast(response)
        if (response.result && response.data) {
            onSuccess(response.data)
        }
    }

    const handleSubmit = (event?: FormEvent) => {
        event?.preventDefault()
        if (formatError) {
            return
        }
        if (touchesHolders) {
            setConfirmSave(true)
            return
        }
        void submit()
    }

    return (
        <Flex gap="spacing-4" alignItems="flex-start" wrap>
            <Card view="outlined" style={{ flex: '1 1 480px', maxWidth: 640, padding: 'var(--g-spacing-6)' }}>
                <form onSubmit={handleSubmit}>
                    <Flex direction="column" gap="spacing-5">
                        {catalog && !catalog.grant.allowed && (
                            <Alert
                                theme="warning"
                                message={`Making or changing a ${kind.replace('_', ' ')} role needs ${catalog.grant.needs}, which you do not hold.`}
                            />
                        )}
                        <FormField label="Type" error={errors.kind} required qa="role-kind">
                            {(id) => (
                                <Select
                                    id={id}
                                    value={[kind]}
                                    getOptionText={optionText}
                                    options={ROLE_KIND_OPTIONS}
                                    renderSelectedOptions={([option]) =>
                                        option && <RoleKindLabel kind={option.value} />
                                    }
                                    disabled={editing !== undefined}
                                    onUpdate={(next) => {
                                        setKind(next[0] as RoleKind)
                                        setChosen([])
                                    }}
                                    width="max"
                                />
                            )}
                        </FormField>
                        <FormField label="Name" error={errors.name} required qa="role-name">
                            {(id) => (
                                <TextInput
                                    id={id}
                                    value={name}
                                    onUpdate={changeName}
                                    validationState={errors.name ? 'invalid' : undefined}
                                    note={`${NAME_MAX} characters max, unique among roles of the type`}
                                    autoFocus
                                />
                            )}
                        </FormField>
                        <FormField label="Slug" error={errors.slug ?? formatError} qa="role-slug">
                            {(id) => (
                                <TextInput
                                    id={id}
                                    value={editing ? editing.slug : slug}
                                    onUpdate={(next) => {
                                        setSlugTouched(true)
                                        setSlug(next)
                                    }}
                                    disabled={editing !== undefined}
                                    validationState={errors.slug || formatError ? 'invalid' : undefined}
                                    note={
                                        editing
                                            ? 'The slug is the role’s address and cannot be changed.'
                                            : 'What bindings name the role by; it cannot be changed later. Left empty, one is made from the name. Cannot start with tlsc-.'
                                    }
                                />
                            )}
                        </FormField>
                        <FormField label="Description" error={errors.description} qa="role-description">
                            {(id) => (
                                <TextArea
                                    id={id}
                                    value={description}
                                    onUpdate={setDescription}
                                    minRows={5}
                                    validationState={errors.description ? 'invalid' : undefined}
                                    note={`${DESCRIPTION_MAX} characters max`}
                                />
                            )}
                        </FormField>
                        <FormField label="Permissions" error={errors.permissions} required qa="role-permissions">
                            {(id) => (
                                <Select
                                    id={id}
                                    multiple
                                    filterable
                                    hasCounter
                                    width="max"
                                    value={permissions}
                                    disabled={catalog === null}
                                    placeholder="Select permissions…"
                                    filterPlaceholder="Search permissions…"
                                    getOptionText={optionText}
                                    options={(catalog?.permissions ?? []).map((choice) => ({
                                        value: choice.name,
                                        text: choice.name,
                                        disabled: locked.includes(choice.name) || !choice.allowed,
                                        content: (
                                            <span title={optionReason(choice, locked.includes(choice.name))}>
                                                {choice.name}
                                            </span>
                                        ),
                                    }))}
                                    onUpdate={(next) => setChosen([...next, ...unknown])}
                                />
                            )}
                        </FormField>
                        <Flex justifyContent="flex-end" gap="spacing-2">
                            <Button view="outlined" onClick={onCancel}>
                                <Button.Icon side="start">
                                    <Xmark />
                                </Button.Icon>
                                Cancel
                            </Button>
                            <SubmitButton
                                view="action"
                                type="submit"
                                qa="role-submit"
                                loading={submitting}
                                disabled={!catalog?.grant.allowed}
                                icon={<Check />}
                            >
                                {submitText}
                            </SubmitButton>
                        </Flex>
                    </Flex>
                </form>
                {editing && (
                    <ConfirmDialog
                        open={confirmSave}
                        caption="Change what the role gives?"
                        confirmText="Save"
                        loading={submitting}
                        onConfirm={() => void submit()}
                        onClose={() => setConfirmSave(false)}
                    >
                        {`The role has ${bindingCountText(editing.bindingCount)}. Everyone who holds it gets the change at once.`}
                    </ConfirmDialog>
                )}
            </Card>
            <Card
                view="outlined"
                qa="role-allows"
                style={{
                    flex: '1 1 420px',
                    padding: 'var(--g-spacing-4)',
                    position: 'sticky',
                    top: 'var(--g-spacing-4)',
                }}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="subheader-2">What the role allows</Text>
                    <Text color="secondary">
                        {kind === 'global'
                            ? 'Everyone who holds the role gets this, across the whole server.'
                            : 'Everyone who holds the role gets this, on the object it is granted on.'}
                    </Text>
                    <PermissionTable rows={permissionRows(permissions, catalog?.permissions ?? [])} />
                </Flex>
            </Card>
        </Flex>
    )
}

/** Why a permission in the picker is out of reach, shown on hover; '' when it is not. */
function optionReason(choice: PermissionChoice, locked: boolean): string {
    return locked ? 'Every role on an object gives read' : choiceReason(choice)
}
