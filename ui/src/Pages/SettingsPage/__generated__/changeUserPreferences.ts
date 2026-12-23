/* tslint:disable */
/* eslint-disable */
// @generated
// This file was automatically generated and should not be edited.

import {
  OrderDirection,
  LanguageTranslation,
} from './../../../__generated__/globalTypes'

// ====================================================
// GraphQL mutation operation: changeUserPreferences
// ====================================================

export interface changeUserPreferences_changeUserPreferences {
  __typename: 'UserPreferences'
  id: string
  language: LanguageTranslation | null
  /**
   * The field used to sort the media of albums, when no other sorting has been selected
   */
  defaultAlbumOrderBy: string | null
  /**
   * The direction used to sort the media and subalbums of albums, when no other sorting has been selected
   */
  defaultAlbumOrderDirection: OrderDirection | null
}

export interface changeUserPreferences {
  /**
   * Change user preferences for the logged in user, omitted preferences are left unchanged
   */
  changeUserPreferences: changeUserPreferences_changeUserPreferences
}

export interface changeUserPreferencesVariables {
  language?: string | null
  defaultAlbumOrderBy?: string | null
  defaultAlbumOrderDirection?: OrderDirection | null
}
