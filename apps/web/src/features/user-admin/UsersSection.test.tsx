import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import type { MonitorClient, UserAdminView } from '../../entities/monitor';
import { UsersSection } from './UsersSection';

const adminUser: UserAdminView = {
  id: '018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2',
  username: 'admin1',
  role: 'admin',
  disabled: false,
  createdAt: '2026-11-01T12:00:00.123456Z',
};
const viewerUser: UserAdminView = {
  id: '018f22d3-1d6a-7cc0-a37b-46fc3fafdcb3',
  username: 'viewer1',
  role: 'viewer',
  disabled: true,
  createdAt: '2026-11-01T12:00:00.123456Z',
};

function clientWithUsers(pages: UserAdminView[][]): MonitorClient {
  const listUsers = vi.fn();
  for (const page of pages) {
    listUsers.mockResolvedValueOnce({
      kind: 'success',
      data: { items: page },
    });
  }
  listUsers.mockResolvedValue({
    kind: 'success',
    data: { items: pages[pages.length - 1] ?? [] },
  });
  return {
    listUsers,
    createUser: vi.fn(),
    setUserRole: vi.fn(),
    setUserDisabled: vi.fn(),
    deleteUser: vi.fn(),
  } as unknown as MonitorClient;
}

it('lists users with roles and enabled state', async () => {
  render(<UsersSection client={clientWithUsers([[adminUser, viewerUser]])} />);
  expect(await screen.findAllByTestId('user-entry')).toHaveLength(2);
  expect(screen.getByText('admin1')).toBeInTheDocument();
  expect(screen.getByText('viewer1')).toBeInTheDocument();
  expect(screen.getByTestId('user-disabled-badge')).toHaveTextContent(
    'Disabled',
  );
  expect(screen.getByLabelText('Role for viewer1')).toHaveValue('viewer');
});

it('creates a user and refreshes the list', async () => {
  const api = clientWithUsers([[adminUser], [adminUser, viewerUser]]);
  api.createUser = vi.fn().mockResolvedValue({
    kind: 'success',
    data: viewerUser,
  });
  render(<UsersSection client={api} />);
  await screen.findByText('admin1');

  await userEvent.type(screen.getByLabelText('Username'), 'viewer1');
  await userEvent.type(screen.getByLabelText('Password'), 'viewer-password-1');
  await userEvent.selectOptions(
    screen.getByLabelText('New user role'),
    'viewer',
  );
  await userEvent.click(screen.getByRole('button', { name: 'Create user' }));

  await waitFor(() => expect(api.createUser).toHaveBeenCalledTimes(1));
  expect(api.createUser).toHaveBeenCalledWith(
    { username: 'viewer1', password: 'viewer-password-1', role: 'viewer' },
    expect.any(AbortSignal),
  );
  expect(await screen.findByText('viewer1')).toBeInTheDocument();
});

it('surfaces duplicate username errors in the create form', async () => {
  const api = clientWithUsers([[adminUser]]);
  api.createUser = vi.fn().mockResolvedValue({
    kind: 'error',
    error: {
      kind: 'http',
      status: 409,
      message: 'The username is already taken.',
    },
  });
  render(<UsersSection client={api} />);
  await screen.findByText('admin1');
  await userEvent.type(screen.getByLabelText('Username'), 'admin1');
  await userEvent.type(screen.getByLabelText('Password'), 'whatever-password');
  await userEvent.click(screen.getByRole('button', { name: 'Create user' }));
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'The username is already taken.',
  );
});

it('surfaces the last-admin guard when demoting the final admin', async () => {
  const api = clientWithUsers([[adminUser]]);
  api.setUserRole = vi.fn().mockResolvedValue({
    kind: 'error',
    error: {
      kind: 'http',
      status: 409,
      message: 'The last admin cannot be removed or demoted.',
    },
  });
  render(<UsersSection client={api} />);
  await screen.findByText('admin1');
  await userEvent.selectOptions(
    screen.getByLabelText('Role for admin1'),
    'viewer',
  );
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'The last admin cannot be removed or demoted.',
  );
  expect(api.setUserRole).toHaveBeenCalledWith(
    adminUser.id,
    'viewer',
    expect.any(AbortSignal),
  );
});

it('deletes a user only after explicit confirmation', async () => {
  const api = clientWithUsers([[adminUser, viewerUser], [adminUser]]);
  api.deleteUser = vi.fn().mockResolvedValue({ kind: 'success', data: null });
  render(<UsersSection client={api} />);
  await screen.findByText('viewer1');

  await userEvent.click(withinRow('viewer1', 'button', { name: 'Delete' }));
  expect(api.deleteUser).not.toHaveBeenCalled();
  await userEvent.click(
    withinRow('viewer1', 'button', { name: 'Delete permanently' }),
  );
  await waitFor(() => expect(api.deleteUser).toHaveBeenCalledTimes(1));
  expect(api.deleteUser).toHaveBeenCalledWith(
    viewerUser.id,
    expect.any(AbortSignal),
  );
  await waitFor(() => expect(screen.queryByText('viewer1')).toBeNull());
});

function withinRow(
  username: string,
  role: 'button',
  name: { name: string },
): HTMLElement {
  const entry = screen
    .getAllByTestId('user-entry')
    .find((element) => element.textContent?.includes(username));
  if (!entry) throw new Error(`no row for ${username}`);
  const buttons = Array.from(entry.querySelectorAll('button'));
  const match = buttons.find((button) => button.textContent === name.name);
  if (!match) throw new Error(`no ${role} named ${name.name} for ${username}`);
  return match;
}
