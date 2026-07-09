-- TiDB Cloud schema for the retail-rate bulk upload demo.
-- These CREATE TABLE statements are copied verbatim from the production
-- Aurora MySQL dump (schema_horde_prd.sql, database `horde`) for the 11
-- tables touched by the bulk upload flow, with two deliberate deviations
-- for TiDB compatibility:
--   1. Dropped FULLTEXT KEY on district.origin_zip_code (TiDB does not
--      support FULLTEXT indexes).
--   2. Dropped UNSIGNED on FLOAT/DOUBLE columns (deprecated in MySQL 8 and
--      rejected outright on newer MySQL-compatible engines).
-- Everything else -- column names, types, defaults, and secondary indexes
-- (including USING BTREE hints) -- matches production exactly.
-- Production AUTO_INCREMENT=<n> starting counters were stripped so demo
-- IDs start at 1.

CREATE DATABASE IF NOT EXISTS retail_rate_demo;
USE retail_rate_demo;

DROP TABLE IF EXISTS `district_rate_detail`;
DROP TABLE IF EXISTS `district_rate`;
DROP TABLE IF EXISTS `city_rate_detail`;
DROP TABLE IF EXISTS `city_rate`;
DROP TABLE IF EXISTS `activity_log`;
DROP TABLE IF EXISTS `rate_version`;
DROP TABLE IF EXISTS `bulk`;
DROP TABLE IF EXISTS `district`;
DROP TABLE IF EXISTS `product_type`;
DROP TABLE IF EXISTS `city`;
DROP TABLE IF EXISTS `country`;

CREATE TABLE `country` (
  `id` int NOT NULL AUTO_INCREMENT,
  `code` varchar(150) NOT NULL DEFAULT '',
  `name` varchar(150) NOT NULL DEFAULT '',
  `status` varchar(50) NOT NULL DEFAULT 'inactive',
  `currency` varchar(10) DEFAULT NULL,
  `updated_by` int NOT NULL DEFAULT '0',
  `created_by` int NOT NULL DEFAULT '0',
  `created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`),
  KEY `code` (`code`),
  KEY `idx_name` (`name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `city` (
  `id` int NOT NULL AUTO_INCREMENT,
  `code` varchar(45) DEFAULT NULL,
  `name` varchar(45) DEFAULT NULL,
  `is_active` varchar(50) NOT NULL DEFAULT 'INACTIVE',
  `timezone` varchar(10) DEFAULT NULL,
  `created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  `country_id` int NOT NULL,
  `free_trade_zone` varchar(50) DEFAULT 'no',
  `created_by` bigint DEFAULT NULL,
  `updated_by` bigint DEFAULT NULL,
  `origin_transit` varchar(45) DEFAULT NULL,
  `destination_transit` varchar(45) DEFAULT NULL,
  `district_default` varchar(45) DEFAULT '',
  `is_sunday_delivery` tinyint(1) NOT NULL DEFAULT '0',
  PRIMARY KEY (`id`),
  KEY `fk_city_country1_idx` (`country_id`),
  KEY `code_idx` (`code`),
  KEY `is_active_id` (`is_active`),
  KEY `name_idx` (`name`),
  KEY `free_trade_zone_idx` (`free_trade_zone`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `product_type` (
  `product_type_id` int unsigned NOT NULL AUTO_INCREMENT,
  `product_type_code` varchar(50) NOT NULL DEFAULT '',
  `product_type_description` text,
  `product_type_status` varchar(50) NOT NULL DEFAULT 'ACTIVE',
  `product_type_priority` int NOT NULL,
  `product_type_cargo_product_type_code` varchar(50) DEFAULT NULL,
  `updated_by` int NOT NULL DEFAULT '0',
  `created_by` int NOT NULL DEFAULT '0',
  `created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`product_type_id`),
  KEY `idx_product_type_code` (`product_type_code`),
  KEY `idx_product_type_status` (`product_type_status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `district` (
  `id` int NOT NULL AUTO_INCREMENT,
  `code` varchar(100) DEFAULT NULL,
  `name` varchar(250) DEFAULT NULL,
  `type` varchar(50) NOT NULL DEFAULT 'within-city',
  `city_id` int NOT NULL,
  `ursa_code` varchar(45) DEFAULT NULL,
  `origin_zip_code` text,
  `destination_zip_code` text,
  `vendor_branch_code` varchar(100) DEFAULT '',
  `vendor_origin_code` varchar(255) DEFAULT NULL,
  `vendor_destination_code` varchar(255) DEFAULT NULL,
  `vendor_code` varchar(100) NOT NULL DEFAULT '',
  `created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  `status` varchar(50) NOT NULL DEFAULT 'INACTIVE',
  `is_cod` varchar(50) NOT NULL DEFAULT 'no',
  `is_ptpos` varchar(50) NOT NULL DEFAULT 'no',
  `sla_origin` float DEFAULT '0',
  `sla_destination` float DEFAULT '0',
  `min_sla_origin` float DEFAULT '0',
  `max_sla_origin` float DEFAULT '0',
  `min_sla_destination` float DEFAULT '0',
  `max_sla_destination` float DEFAULT '0',
  `created_by` int NOT NULL DEFAULT '0',
  `updated_by` int NOT NULL DEFAULT '0',
  `area_type` varchar(100) NOT NULL DEFAULT '',
  `vendor_type` varchar(50) DEFAULT '',
  PRIMARY KEY (`id`),
  KEY `fk_district_city1_idx` (`city_id`),
  KEY `ursa_code_idx` (`ursa_code`),
  KEY `code_idx` (`code`),
  KEY `type_idx` (`type`),
  KEY `name_idx` (`name`),
  KEY `idx_vendor_code` (`vendor_code`),
  KEY `idx_status` (`status`),
  KEY `idx_sla_origin` (`sla_origin`),
  KEY `idx_sla_destination` (`sla_destination`),
  KEY `idx_vendor_origin_code` (`vendor_origin_code`),
  KEY `idx_vendor_destiantion_code` (`vendor_destination_code`),
  KEY `idx_vendor_branch_code` (`vendor_branch_code`),
  KEY `idx_city_id_ursa_code` (`city_id`,`ursa_code`),
  KEY `idx_city_id_status_ursa_code` (`city_id`,`status`,`ursa_code`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `bulk` (
  `id` int NOT NULL AUTO_INCREMENT,
  `activity_name` varchar(200) NOT NULL,
  `archive_type` varchar(45) NOT NULL DEFAULT '',
  `status` varchar(50) NOT NULL,
  `archive_file` varchar(200) NOT NULL,
  `created_by` int NOT NULL,
  `created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `error_log` longtext,
  `client_id` int DEFAULT NULL,
  `partner_id` int DEFAULT '0',
  `booked_by` int DEFAULT '0',
  `booked_type` varchar(100) DEFAULT NULL,
  `description` text,
  `total_data_processed` int DEFAULT '0',
  `total_data` int DEFAULT '0',
  `meta` text,
  `scheduler_active_date` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_search` (`activity_name`,`archive_type`,`status`),
  KEY `idx_activity_name` (`activity_name`),
  KEY `idx_archive_type` (`archive_type`),
  KEY `idx_bulk_status` (`status`),
  KEY `bulk_partner_id_IDX` (`partner_id`) USING BTREE,
  KEY `bulk_booked_by_IDX` (`booked_by`) USING BTREE,
  KEY `bulk_booked_type_IDX` (`booked_type`) USING BTREE,
  KEY `idx_created_by` (`created_by`),
  KEY `idx_created_at` (`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `rate_version` (
  `rate_version_id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `rate_version_name` varchar(250) NOT NULL,
  `rate_version_start_date` timestamp NULL DEFAULT NULL,
  `rate_version_end_date` timestamp NULL DEFAULT NULL,
  `rate_version_created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `rate_version_updated_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `rate_version_created_by` int NOT NULL DEFAULT '0',
  `rate_version_updated_by` int DEFAULT NULL,
  `rate_version_bulk_id` int NOT NULL DEFAULT '0',
  `rate_version_status` varchar(50) DEFAULT NULL,
  `total_city_rate` int DEFAULT NULL,
  `total_district_rate` int DEFAULT NULL,
  `total_client_city_rate` int DEFAULT NULL,
  `total_client_district_rate` int DEFAULT NULL,
  `rate_version_client_id` int NOT NULL DEFAULT '0',
  `rate_version_type` varchar(50) NOT NULL DEFAULT 'base',
  `rate_version_base_id` int NOT NULL DEFAULT '0',
  `rate_version_status_updated_at` timestamp NULL DEFAULT NULL,
  `rate_version_status_updated_by` int DEFAULT '0',
  `rate_version_status_updated_reason` text,
  `rate_version_client_discount` double DEFAULT NULL,
  `rate_version_archive_status` varchar(30) NOT NULL DEFAULT '',
  `rate_version_currency` varchar(3) NOT NULL DEFAULT 'IDR',
  `insurance_type` varchar(255) DEFAULT NULL,
  `insurance_value_percentage` float DEFAULT '0',
  `rate_version_price_type` varchar(255) DEFAULT 'legacy',
  `rate_version_type_base_name` varchar(255) DEFAULT NULL,
  `rate_version_custom_3lc` text,
  `discount_product_types` json DEFAULT NULL,
  PRIMARY KEY (`rate_version_id`),
  UNIQUE KEY `id` (`rate_version_id`),
  UNIQUE KEY `idx_rate_version_name` (`rate_version_name`) USING BTREE,
  KEY `idx_start_date` (`rate_version_start_date`),
  KEY `idx_end_date` (`rate_version_end_date`),
  KEY `idx_rate_version_bulk_id` (`rate_version_bulk_id`),
  KEY `idx_rate_version_status` (`rate_version_status`),
  KEY `idx_rate_version_type` (`rate_version_type`) USING BTREE,
  KEY `idx_rate_version_client_id` (`rate_version_client_id`) USING BTREE,
  KEY `idx_rate_version_base_id` (`rate_version_base_id`) USING BTREE,
  KEY `idx_rate_version_archive_status` (`rate_version_archive_status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `activity_log` (
  `id` bigint NOT NULL AUTO_INCREMENT,
  `ip_address` varchar(45) DEFAULT NULL,
  `kid` varchar(100) DEFAULT NULL,
  `action` varchar(120) DEFAULT NULL,
  `account_id` int NOT NULL,
  `created_at` timestamp(6) NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  `created_date` date NULL DEFAULT (curdate()),
  PRIMARY KEY (`id`),
  KEY `fk_account_history_account1_idx` (`account_id`),
  KEY `activity_log_action_IDX` (`action`) USING BTREE,
  KEY `idx_kid` (`kid`),
  KEY `idx_created_date` (`created_date`),
  KEY `idx_al_acc_id_action_created_at` (`account_id`,`action`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `city_rate` (
  `city_rate_id` int unsigned NOT NULL AUTO_INCREMENT,
  `city_rate_origin_id` varchar(10) NOT NULL DEFAULT '',
  `city_rate_destination_id` varchar(10) NOT NULL DEFAULT '',
  `city_rate_product_type` varchar(15) NOT NULL DEFAULT '',
  `city_rate_service_type` varchar(50) NOT NULL DEFAULT 'package',
  `city_rate_version` varchar(250) DEFAULT NULL,
  `city_rate_commodity_id` int unsigned NOT NULL DEFAULT '0',
  `city_rate_created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `city_rate_updated_at` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  `city_rate_created_by` int NOT NULL DEFAULT '0',
  `city_rate_updated_by` int NOT NULL DEFAULT '0',
  `city_rate_start_date` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `city_rate_end_date` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (`city_rate_id`),
  KEY `fk_base_rate_commodity1_idx` (`city_rate_commodity_id`),
  KEY `idx_base_rate_origin` (`city_rate_origin_id`),
  KEY `idx_base_rate_destination` (`city_rate_destination_id`),
  KEY `idx_version` (`city_rate_version`),
  KEY `idx_city_rate_start_date` (`city_rate_start_date`),
  KEY `idx_city_rate_end_date` (`city_rate_end_date`),
  KEY `idx_product_type` (`city_rate_product_type`),
  KEY `idx_service_type` (`city_rate_service_type`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `city_rate_detail` (
  `city_rate_detail_id` int unsigned NOT NULL AUTO_INCREMENT,
  `city_rate_detail_type` varchar(25) DEFAULT NULL,
  `city_rate_detail_range_type` varchar(50) DEFAULT NULL,
  `city_rate_detail_start` float NOT NULL,
  `city_rate_detail_end` float NOT NULL,
  `city_rate_detail_publish_rate` double NOT NULL,
  `city_rate_detail_shipping_surcharge_rate` double NOT NULL,
  `city_rate_detail_document_surcharge_rate` double NOT NULL DEFAULT '0',
  `city_rate_id` int unsigned NOT NULL,
  `city_rate_detail_created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `city_rate_detail_updated_at` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`city_rate_detail_id`),
  KEY `idx_base_rate_id` (`city_rate_id`),
  KEY `idx_base_rate_detail_type` (`city_rate_detail_type`),
  KEY `idx_base_rate_detail_range_type` (`city_rate_detail_range_type`),
  KEY `idx_detail_start` (`city_rate_detail_start`),
  KEY `idx_detail_end` (`city_rate_detail_end`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `district_rate` (
  `district_rate_id` int unsigned NOT NULL AUTO_INCREMENT,
  `district_rate_origin_id` varchar(100) DEFAULT NULL,
  `district_rate_destination_id` varchar(100) DEFAULT NULL,
  `district_rate_created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `district_rate_updated_at` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  `district_rate_created_by` int unsigned NOT NULL DEFAULT '0',
  `district_rate_updated_by` int unsigned NOT NULL DEFAULT '0',
  `district_rate_version` varchar(250) NOT NULL,
  `district_rate_service_type` varchar(50) NOT NULL DEFAULT 'package',
  `district_rate_product_type` varchar(50) NOT NULL DEFAULT '',
  `district_rate_start_date` timestamp NULL DEFAULT NULL,
  `district_rate_end_date` timestamp NULL DEFAULT NULL,
  PRIMARY KEY (`district_rate_id`),
  KEY `idx_base_district_rate_origin_id` (`district_rate_origin_id`),
  KEY `idx_base_district_rate_destination_id` (`district_rate_destination_id`),
  KEY `idx_district_rate_version` (`district_rate_version`) USING BTREE,
  KEY `idx_district_rate_product_type` (`district_rate_product_type`),
  KEY `idx_rate_service_type` (`district_rate_service_type`),
  KEY `idx_district_rate_start_date` (`district_rate_start_date`),
  KEY `idx_district_rate_end_date` (`district_rate_end_date`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;

CREATE TABLE `district_rate_detail` (
  `district_rate_detail_id` int unsigned NOT NULL AUTO_INCREMENT,
  `district_rate_detail_type` varchar(25) DEFAULT NULL,
  `district_rate_detail_range_type` varchar(50) DEFAULT NULL,
  `district_rate_detail_start` float NOT NULL DEFAULT '0',
  `district_rate_detail_end` float NOT NULL,
  `district_rate_detail_rate` double NOT NULL,
  `district_rate_id` int unsigned NOT NULL,
  `district_rate_detail_created_at` timestamp NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `district_rate_detail_updated_at` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`district_rate_detail_id`),
  KEY `idx_district_rate_id` (`district_rate_id`),
  KEY `idx_district_rate_detail_type` (`district_rate_detail_type`),
  KEY `district_rate_detail_range_type` (`district_rate_detail_range_type`),
  KEY `district_rate_detail_start` (`district_rate_detail_start`),
  KEY `district_rate_detail_end` (`district_rate_detail_end`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;
