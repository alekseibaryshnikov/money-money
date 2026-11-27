import { Navigate, Route, Routes } from 'react-router';
import { AppLayout } from './components/AppLayout';
import { AccountsListPage } from './pages/AccountsListPage';
import { AccountNewPage } from './pages/AccountNewPage';
import { AccountDetailPage } from './pages/AccountDetailPage';
import { TransferNewPage } from './pages/TransferNewPage';
import { TransactionsPage } from './pages/TransactionsPage';
import { NotFoundPage } from './pages/NotFoundPage';

export function AppRoutes() {
  return (
    <Routes>
      <Route element={<AppLayout />}>
        <Route index element={<Navigate to="/accounts" replace />} />
        <Route path="accounts" element={<AccountsListPage />} />
        <Route path="accounts/new" element={<AccountNewPage />} />
        <Route path="accounts/:id" element={<AccountDetailPage />} />
        <Route path="transfers/new" element={<TransferNewPage />} />
        <Route path="transactions" element={<TransactionsPage />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}
