-- TiDB Cloud schema for the OPTIMIZED retail-rate bulk upload demo
-- (see BulkUpload_Optimization_Proposal.docx). Uses a separate database
-- from the v1 demo (retail_rate_demo_v2 vs retail_rate_demo) so both can
-- be seeded and run against the same TiDB Cloud cluster without colliding.
--
-- Base 11 tables are identical to bulk_upload_tool/schema.sql (verbatim
-- production DDL from schema_horde_prd.sql, same two TiDB-compatibility
-- deviations: no FULLTEXT index, no UNSIGNED float/double).
--
-- On top of that, this schema adds what the proposal's Step 5 and Step 6
-- need:
--   1. `job_worker_progress` -- per-worker progress tracking table.
--   2. SHARD_ROW_ID_BITS on the three highest-write-volume tables.
--
-- IMPORTANT CAVEAT (not mentioned in the proposal): SHARD_ROW_ID_BITS only
-- affects tables whose primary key is NOT the clustered index. TiDB
-- defaults new tables with a single integer PRIMARY KEY to a CLUSTERED
-- index (row data physically ordered/keyed by that column), in which case
-- SHARD_ROW_ID_BITS is silently ignored and the tail-hotspot the proposal
-- is trying to fix would still happen. To make Step 6 actually work, the
-- three sharded tables below explicitly declare their primary key
-- NONCLUSTERED so rows get a separate, shardable `_tidb_rowid`.

CREATE DATABASE IF NOT EXISTS retail_rate_demo_v2;
USE retail_rate_demo_v2;

DROP TABLE IF EXISTS `job_worker_progress`;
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

-- SHARDED (proposal Step 6, ~400K rows expected): NONCLUSTERED so
-- SHARD_ROW_ID_BITS actually takes effect (see caveat note at top of file).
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
  PRIMARY KEY (`city_rate_detail_id`) NONCLUSTERED,
  KEY `idx_base_rate_id` (`city_rate_id`),
  KEY `idx_base_rate_detail_type` (`city_rate_detail_type`),
  KEY `idx_base_rate_detail_range_type` (`city_rate_detail_range_type`),
  KEY `idx_detail_start` (`city_rate_detail_start`),
  KEY `idx_detail_end` (`city_rate_detail_end`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3 SHARD_ROW_ID_BITS=4;

-- SHARDED (proposal Step 6, ~600K rows expected): NONCLUSTERED, see above.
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
  PRIMARY KEY (`district_rate_id`) NONCLUSTERED,
  KEY `idx_base_district_rate_origin_id` (`district_rate_origin_id`),
  KEY `idx_base_district_rate_destination_id` (`district_rate_destination_id`),
  KEY `idx_district_rate_version` (`district_rate_version`) USING BTREE,
  KEY `idx_district_rate_product_type` (`district_rate_product_type`),
  KEY `idx_rate_service_type` (`district_rate_service_type`),
  KEY `idx_district_rate_start_date` (`district_rate_start_date`),
  KEY `idx_district_rate_end_date` (`district_rate_end_date`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3 SHARD_ROW_ID_BITS=4;

-- SHARDED (proposal Step 6, largest table, ~1.2M rows expected):
-- NONCLUSTERED, see caveat note at top of file.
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
  PRIMARY KEY (`district_rate_detail_id`) NONCLUSTERED,
  KEY `idx_district_rate_id` (`district_rate_id`),
  KEY `idx_district_rate_detail_type` (`district_rate_detail_type`),
  KEY `district_rate_detail_range_type` (`district_rate_detail_range_type`),
  KEY `district_rate_detail_start` (`district_rate_detail_start`),
  KEY `district_rate_detail_end` (`district_rate_detail_end`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3 SHARD_ROW_ID_BITS=6;

-- New table (proposal Step 5): one row per (job, worker). Each worker only
-- ever touches its own row, so N workers = N independent hot rows instead
-- of 1,000,000 UPDATEs contending on a single `bulk` row.
CREATE TABLE `job_worker_progress` (
  `job_id`     BIGINT    NOT NULL,
  `worker_id`  INT       NOT NULL,
  `rows_done`  INT       DEFAULT 0,
  `updated_at` TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`job_id`, `worker_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb3;
