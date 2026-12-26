import type { ReactElement } from 'react';
import { render, fireEvent } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';

import { ThemeProvider } from '@/hooks/useTheme';
import { AntdRootConfig } from '@/i18n/AntdRootConfig';

export function makeTestQueryClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } });
}

export function renderWithProviders(ui: ReactElement, options?: { queryClient?: QueryClient }) {
  const queryClient = options?.queryClient ?? makeTestQueryClient();
  return render(
    <QueryClientProvider client={queryClient}>
      <AntdRootConfig>
        <ThemeProvider>{ui}</ThemeProvider>
      </AntdRootConfig>
    </QueryClientProvider>,
  );
}

export function fieldLabels(): string[] {
  return Array.from(document.querySelectorAll('.ant-form-item-label label'))
    .map((el) => (el.textContent ?? '').trim())
    .filter(Boolean);
}

function selectRootForField(fieldId: string): HTMLElement {
  const control = document.getElementById(fieldId);
  const select = control?.closest('.ant-select') as HTMLElement | null;
  if (!select) throw new Error(`Select not found for field id: ${fieldId}`);
  return select;
}

function openSelect(select: HTMLElement) {
  const target = (select.querySelector('.ant-select-selector') ?? select) as HTMLElement;
  fireEvent.mouseDown(target);
}

function selectDropdown(select: HTMLElement): HTMLElement {
  const input = select.querySelector('[aria-controls]');
  const listId = input?.getAttribute('aria-controls') ?? '';
  const dropdown = document.getElementById(listId)?.closest('.ant-select-dropdown');
  if (!(dropdown instanceof HTMLElement)) throw new Error('Select dropdown not found');
  return dropdown;
}

function openDropdownOptions(select: HTMLElement): string[] {
  return Array.from(selectDropdown(select).querySelectorAll('.ant-select-item-option'))
    .map((o) => (o.getAttribute('title') ?? o.textContent ?? '').trim())
    .filter(Boolean);
}

export function listSelectOptions(fieldId: string): string[] {
  const native = document.getElementById(fieldId);
  if (native instanceof HTMLSelectElement) {
    return Array.from(native.options)
      .filter((option) => !option.hidden)
      .map((option) => option.text);
  }
  const select = selectRootForField(fieldId);
  openSelect(select);
  const opts = openDropdownOptions(select);
  fireEvent.keyDown(select.querySelector('input') ?? select, { key: 'Escape' });
  return opts;
}

export function chooseSelectOption(fieldId: string, optionText: string) {
  const native = document.getElementById(fieldId);
  if (native instanceof HTMLSelectElement) {
    const option = Array.from(native.options).find((item) => item.text === optionText);
    if (!option) throw new Error(`Option '${optionText}' not found for field '${fieldId}'`);
    fireEvent.change(native, { target: { value: option.value } });
    return;
  }
  const select = selectRootForField(fieldId);
  openSelect(select);
  const option = Array.from(
    selectDropdown(select).querySelectorAll('.ant-select-item-option'),
  ).find((o) => (o.getAttribute('title') ?? o.textContent ?? '').trim() === optionText);
  if (!option) throw new Error(`Option '${optionText}' not found for field '${fieldId}'`);
  fireEvent.click(option);
}
