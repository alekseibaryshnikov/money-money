import type { components, paths } from './schema';

type S = components['schemas'];

export type Account = S['Account'];
export type AccountStatus = S['AccountStatus'];
export type Currency = S['Currency'];
export type Transfer = S['Transfer'];
export type TransferType = S['TransferType'];
export type TransferLeg = S['TransferLeg'];
export type Entry = S['Entry'];
export type EntryFx = S['EntryFx'];
export type Direction = S['Direction'];
export type FxQuote = S['FxQuote'];
export type FxRate = S['FxRate'];
export type Problem = S['Problem'];
export type ProblemCode = Problem['code'];
export type CreateAccountRequest = S['CreateAccountRequest'];
export type UpdateAccountRequest = S['UpdateAccountRequest'];
export type CreateTransferRequest = S['CreateTransferRequest'];
export type FundingRequest = S['FundingRequest'];

export type AccountListQuery = NonNullable<paths['/v1/accounts']['get']['parameters']['query']>;
export type EntryListQuery = NonNullable<paths['/v1/accounts/{id}/entries']['get']['parameters']['query']>;
export type TransferListQuery = NonNullable<paths['/v1/transfers']['get']['parameters']['query']>;
