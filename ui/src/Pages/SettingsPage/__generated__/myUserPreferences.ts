/* tslint:disable */
/* eslint-disable */
// @generated
// This file was automatically generated and should not be edited.

import {
  LanguageTranslation,
  OrderDirection,
} from './../../../__generated__/globalTypes'

// ====================================================
// GraphQL query operation: myUserPreferences
// ====================================================

export interface myUserPreferences_myUserPreferences {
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

export interface myUserPreferences {
  /**
   * User preferences for the logged in user
   */
  myUserPreferences: myUserPreferences_myUserPreferences
}
