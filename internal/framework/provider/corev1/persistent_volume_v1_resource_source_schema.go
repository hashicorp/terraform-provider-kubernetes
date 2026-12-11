// Copyright IBM Corp. 2017, 2026
// SPDX-License-Identifier: MPL-2.0

package corev1

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

// persistentVolumeSourceBlock mirrors SDKv2 persistentVolumeSourceSchema.
func persistentVolumeSourceBlock() schema.ListNestedBlock {
	return pvBlock("The specification of a persistent volume.", true, 1, schema.NestedBlockObject{
		Blocks: map[string]schema.Block{
			"aws_elastic_block_store": pvBlock("Represents an AWS Disk resource that is attached to a kubelet's host machine and then exposed to the pod. More info: https://kubernetes.io/docs/concepts/storage/volumes#awselasticblockstore", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"fs_type":   pvString("Filesystem type of the volume that you want to mount. Tip: Ensure that the filesystem type is supported by the host operating system. Examples: \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified. More info: https://kubernetes.io/docs/concepts/storage/volumes#awselasticblockstore", ""),
					"partition": pvInt("The partition in the volume that you want to mount. If omitted, the default is to mount by volume name. Examples: For volume /dev/sda1, you specify the partition as \"1\". Similarly, the volume partition for /dev/sda is \"0\" (or you can leave the property empty).", 0),
					"read_only": pvBool("Whether to set the read-only property in VolumeMounts to \"true\". If omitted, the default is \"false\". More info: https://kubernetes.io/docs/concepts/storage/volumes#awselasticblockstore", false),
					"volume_id": pvRequiredString("Unique ID of the persistent disk resource in AWS (Amazon EBS volume). More info: https://kubernetes.io/docs/concepts/storage/volumes#awselasticblockstore"),
				},
			}),
			"azure_disk": pvBlock("Represents an Azure Data Disk mount on the host and bind mount to the pod.", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"caching_mode":  pvRequiredString("Host Caching mode: None, Read Only, Read Write."),
					"data_disk_uri": pvRequiredString("The URI the data disk in the blob storage"),
					"disk_name":     pvRequiredString("The Name of the data disk in the blob storage"),
					"fs_type":       pvString("Filesystem type to mount. Must be a filesystem type supported by the host operating system. Ex. \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified.", ""),
					"kind":          pvAssignedString("The type for the data disk. Expected values: Shared, Dedicated, Managed. Defaults to Shared"),
					"read_only":     pvBool("Whether to force the read-only setting in VolumeMounts. Defaults to false (read/write).", false),
				},
			}),
			"azure_file": pvBlock("Represents an Azure File Service mount on the host and bind mount to the pod.", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"read_only":        pvBool("Whether to force the read-only setting in VolumeMounts. Defaults to false (read/write).", false),
					"secret_name":      pvRequiredString("The name of secret that contains Azure Storage Account Name and Key"),
					"secret_namespace": pvString("The namespace of the secret that contains Azure Storage Account Name and Key. For Kubernetes up to 1.18.x the default is the same as the Pod. For Kubernetes 1.19.x and later the default is \"default\" namespace.", ""),
					"share_name":       pvRequiredString("Share Name"),
				},
			}),
			"ceph_fs": pvBlock("Represents a Ceph FS mount on the host that shares a pod's lifetime", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"monitors":    pvRequiredSet("Monitors is a collection of Ceph monitors. More info: https://examples.k8s.io/volumes/cephfs/README.md#how-to-use-it"),
					"path":        pvString("Used as the mounted root, rather than the full Ceph tree, default is /", ""),
					"read_only":   pvBool("Whether to force the read-only setting in VolumeMounts. Defaults to `false` (read/write). More info: https://examples.k8s.io/volumes/cephfs/README.md#how-to-use-it", false),
					"secret_file": pvString("The path to key ring for User, default is `/etc/ceph/user.secret`. More info: https://examples.k8s.io/volumes/cephfs/README.md#how-to-use-it", ""),
					"user":        pvString("User is the rados user name, default is admin. More info: https://examples.k8s.io/volumes/cephfs/README.md#how-to-use-it", ""),
				},
				Blocks: map[string]schema.Block{
					"secret_ref": pvBlock("Reference to the authentication secret for User, default is empty. More info: https://examples.k8s.io/volumes/cephfs/README.md#how-to-use-it", false, 1, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"name":      pvString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", ""),
							"namespace": pvAssignedString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names"),
						},
					}),
				},
			}),
			"cinder": pvBlock("Represents a cinder volume attached and mounted on kubelets host machine. More info: https://examples.k8s.io/mysql-cinder-pd/README.md", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"fs_type":   pvString("Filesystem type to mount. Must be a filesystem type supported by the host operating system. Examples: \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified. More info: https://examples.k8s.io/mysql-cinder-pd/README.md", ""),
					"read_only": pvBool("Whether to force the read-only setting in VolumeMounts. Defaults to false (read/write). More info: https://examples.k8s.io/mysql-cinder-pd/README.md", false),
					"volume_id": pvRequiredString("Volume ID used to identify the volume in Cinder. More info: https://examples.k8s.io/mysql-cinder-pd/README.md"),
				},
			}),
			"csi": pvBlock("Represents a CSI Volume. More info: https://kubernetes.io/docs/concepts/storage/volumes#csi", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"driver":            pvRequiredString("the name of the volume driver to use. More info: https://kubernetes.io/docs/concepts/storage/volumes/#csi"),
					"fs_type":           pvString("Filesystem type to mount. Must be a filesystem type supported by the host operating system. Ex. \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified.", ""),
					"read_only":         pvBool("Whether to set the read-only property in VolumeMounts to \"true\". If omitted, the default is \"false\". More info: https://kubernetes.io/docs/concepts/storage/volumes#csi", false),
					"volume_attributes": pvMap("Attributes of the volume to publish."),
					"volume_handle":     pvRequiredString("A string value that uniquely identifies the volume. More info: https://kubernetes.io/docs/concepts/storage/volumes/#csi"),
				},
				Blocks: map[string]schema.Block{
					"controller_expand_secret_ref": pvBlock("A reference to the secret object containing sensitive information to pass to the CSI driver to complete the CSI ControllerExpandVolume call.", false, 1, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"name":      pvString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", ""),
							"namespace": pvAssignedString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names"),
						},
					}),
					"controller_publish_secret_ref": pvBlock("A reference to the secret object containing sensitive information to pass to the CSI driver to complete the CSI ControllerPublishVolume and ControllerUnpublishVolume calls.", false, 1, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"name":      pvString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", ""),
							"namespace": pvAssignedString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names"),
						},
					}),
					"node_publish_secret_ref": pvBlock("A reference to the secret object containing sensitive information to pass to the CSI driver to complete the CSI NodePublishVolume and NodeUnpublishVolume calls.", false, 1, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"name":      pvString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", ""),
							"namespace": pvAssignedString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names"),
						},
					}),
					"node_stage_secret_ref": pvBlock("A reference to the secret object containing sensitive information to pass to the CSI driver to complete the CSI NodeStageVolume and NodeStageVolume and NodeUnstageVolume calls.", false, 1, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"name":      pvString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", ""),
							"namespace": pvAssignedString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names"),
						},
					}),
				},
			}),
			"fc": pvBlock("Represents a Fibre Channel resource that is attached to a kubelet's host machine and then exposed to the pod.", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"fs_type":      pvString("Filesystem type to mount. Must be a filesystem type supported by the host operating system. Ex. \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified.", ""),
					"lun":          pvRequiredInt("FC target lun number"),
					"read_only":    pvBool("Whether to force the read-only setting in VolumeMounts. Defaults to false (read/write).", false),
					"target_ww_ns": pvRequiredSet("FC target worldwide names (WWNs)"),
				},
			}),
			"flex_volume": pvBlock("Represents a generic volume resource that is provisioned/attached using an exec based plugin. This is an alpha feature and may change in future.", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"driver":    pvRequiredString("Driver is the name of the driver to use for this volume."),
					"fs_type":   pvString("Filesystem type to mount. Must be a filesystem type supported by the host operating system. Ex. \"ext4\", \"xfs\", \"ntfs\". The default filesystem depends on FlexVolume script.", ""),
					"options":   pvMap("Extra command options if any."),
					"read_only": pvBool("Whether to force the ReadOnly setting in VolumeMounts. Defaults to false (read/write).", false),
				},
				Blocks: map[string]schema.Block{
					"secret_ref": pvBlock("Reference to the secret object containing sensitive information to pass to the plugin scripts. This may be empty if no secret object is specified. If the secret object contains more than one secret, all secrets are passed to the plugin scripts.", false, 1, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"name":      pvString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", ""),
							"namespace": pvAssignedString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names"),
						},
					}),
				},
			}),
			"flocker": pvBlock("Represents a Flocker volume attached to a kubelet's host machine and exposed to the pod for its usage. This depends on the Flocker control service being running", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"dataset_name": pvString("Name of the dataset stored as metadata -> name on the dataset for Flocker should be considered as deprecated", ""),
					"dataset_uuid": pvString("UUID of the dataset. This is unique identifier of a Flocker dataset", ""),
				},
			}),
			"gce_persistent_disk": pvBlock("Represents a GCE Disk resource that is attached to a kubelet's host machine and then exposed to the pod. Provisioned by an admin. More info: https://kubernetes.io/docs/concepts/storage/volumes#gcepersistentdisk", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"fs_type":   pvString("Filesystem type of the volume that you want to mount. Tip: Ensure that the filesystem type is supported by the host operating system. Examples: \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified. More info: https://kubernetes.io/docs/concepts/storage/volumes#gcepersistentdisk", ""),
					"partition": pvInt("The partition in the volume that you want to mount. If omitted, the default is to mount by volume name. Examples: For volume /dev/sda1, you specify the partition as \"1\". Similarly, the volume partition for /dev/sda is \"0\" (or you can leave the property empty). More info: https://kubernetes.io/docs/concepts/storage/volumes#gcepersistentdisk", 0),
					"pd_name":   pvRequiredString("Unique name of the PD resource in GCE. Used to identify the disk in GCE. More info: https://kubernetes.io/docs/concepts/storage/volumes#gcepersistentdisk"),
					"read_only": pvBool("Whether to force the ReadOnly setting in VolumeMounts. Defaults to false. More info: https://kubernetes.io/docs/concepts/storage/volumes#gcepersistentdisk", false),
				},
			}),
			"glusterfs": pvBlock("Represents a Glusterfs volume that is attached to a host and exposed to the pod. Provisioned by an admin. More info: https://examples.k8s.io/volumes/glusterfs/README.md", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"endpoints_name": pvRequiredString("The endpoint name that details Glusterfs topology. More info: https://examples.k8s.io/volumes/glusterfs/README.md#create-a-pod"),
					"path":           pvRequiredString("The Glusterfs volume path. More info: https://examples.k8s.io/volumes/glusterfs/README.md#create-a-pod"),
					"read_only":      pvBool("Whether to force the Glusterfs volume to be mounted with read-only permissions. Defaults to false. More info: https://examples.k8s.io/volumes/glusterfs/README.md#create-a-pod", false),
				},
			}),
			"host_path": pvBlock("Represents a directory on the host. Provisioned by a developer or tester. This is useful for single-node development and testing only! On-host storage is not supported in any way and WILL NOT WORK in a multi-node cluster. More info: https://kubernetes.io/docs/concepts/storage/volumes#hostpath", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"path": pvString("Path of the directory on the host. More info: https://kubernetes.io/docs/concepts/storage/volumes#hostpath", ""),
					"type": pvString("Type for HostPath volume. Allowed values are \"\" (default), DirectoryOrCreate, Directory, FileOrCreate, File, Socket, CharDevice and BlockDevice", "",
						stringvalidator.OneOf("", "DirectoryOrCreate", "Directory", "FileOrCreate", "File", "Socket", "CharDevice", "BlockDevice")),
				},
			}),
			"iscsi": pvBlock("Represents an ISCSI Disk resource that is attached to a kubelet's host machine and then exposed to the pod. Provisioned by an admin.", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"fs_type":         pvString("Filesystem type of the volume that you want to mount. Tip: Ensure that the filesystem type is supported by the host operating system. Examples: \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified. More info: https://kubernetes.io/docs/concepts/storage/volumes#iscsi", ""),
					"iqn":             pvRequiredString("Target iSCSI Qualified Name."),
					"iscsi_interface": pvString("iSCSI interface name that uses an iSCSI transport. Defaults to 'default' (tcp).", "default"),
					"lun":             pvInt("iSCSI target lun number.", 0),
					"read_only":       pvBool("Whether to force the read-only setting in VolumeMounts. Defaults to false.", false),
					"target_portal":   pvRequiredString("iSCSI target portal. The portal is either an IP or ip_addr:port if the port is other than default (typically TCP ports 860 and 3260)."),
				},
			}),
			"local": pvBlock("Represents a mounted local storage device such as a disk, partition or directory. Local volumes can only be used as a statically created PersistentVolume. Dynamic provisioning is not supported yet. More info: https://kubernetes.io/docs/concepts/storage/volumes#local", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"path": pvString("Path of the directory on the host. More info: https://kubernetes.io/docs/concepts/storage/volumes#local", ""),
				},
			}),
			"nfs": pvBlock("Represents an NFS mount on the host. Provisioned by an admin. More info: https://kubernetes.io/docs/concepts/storage/volumes#nfs", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"path":      pvRequiredString("Path that is exported by the NFS server. More info: https://kubernetes.io/docs/concepts/storage/volumes#nfs"),
					"read_only": pvBool("Whether to force the NFS export to be mounted with read-only permissions. Defaults to false. More info: https://kubernetes.io/docs/concepts/storage/volumes#nfs", false),
					"server":    pvRequiredString("Server is the hostname or IP address of the NFS server. More info: https://kubernetes.io/docs/concepts/storage/volumes#nfs"),
				},
			}),
			"photon_persistent_disk": pvBlock("Represents a PhotonController persistent disk attached and mounted on kubelets host machine", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"fs_type": pvString("Filesystem type to mount. Must be a filesystem type supported by the host operating system. Ex. \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified.", ""),
					"pd_id":   pvRequiredString("ID that identifies Photon Controller persistent disk"),
				},
			}),
			"quobyte": pvBlock("Quobyte represents a Quobyte mount on the host that shares a pod's lifetime", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"group":     pvString("Group to map volume access to Default is no group", ""),
					"read_only": pvBool("Whether to force the Quobyte volume to be mounted with read-only permissions. Defaults to false.", false),
					"registry":  pvRequiredString("Registry represents a single or multiple Quobyte Registry services specified as a string as host:port pair (multiple entries are separated with commas) which acts as the central registry for volumes"),
					"user":      pvString("User to map volume access to Defaults to serivceaccount user", ""),
					"volume":    pvRequiredString("Volume is a string that references an already created Quobyte volume by name."),
				},
			}),
			"rbd": pvBlock("Represents a Rados Block Device mount on the host that shares a pod's lifetime. More info: https://examples.k8s.io/volumes/rbd/README.md", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"ceph_monitors": pvRequiredSet("A collection of Ceph monitors. More info: https://examples.k8s.io/volumes/rbd/README.md#how-to-use-it"),
					"fs_type":       pvString("Filesystem type of the volume that you want to mount. Tip: Ensure that the filesystem type is supported by the host operating system. Examples: \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified. More info: https://kubernetes.io/docs/concepts/storage/volumes#rbd", ""),
					"keyring":       pvAssignedString("Keyring is the path to key ring for RBDUser. Default is /etc/ceph/keyring. More info: https://examples.k8s.io/volumes/rbd/README.md#how-to-use-it"),
					"rados_user":    pvString("The rados user name. Default is admin. More info: https://examples.k8s.io/volumes/rbd/README.md#how-to-use-it", "admin"),
					"rbd_image":     pvRequiredString("The rados image name. More info: https://examples.k8s.io/volumes/rbd/README.md#how-to-use-it"),
					"rbd_pool":      pvString("The rados pool name. Default is rbd. More info: https://examples.k8s.io/volumes/rbd/README.md#how-to-use-it.", "rbd"),
					"read_only":     pvBool("Whether to force the read-only setting in VolumeMounts. Defaults to false. More info: https://examples.k8s.io/volumes/rbd/README.md#how-to-use-it", false),
				},
				Blocks: map[string]schema.Block{
					"secret_ref": pvBlock("Name of the authentication secret for RBDUser. If provided overrides keyring. Default is nil. More info: https://examples.k8s.io/volumes/rbd/README.md#how-to-use-it", false, 1, schema.NestedBlockObject{
						Attributes: map[string]schema.Attribute{
							"name":      pvString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names", ""),
							"namespace": pvAssignedString("Name of the referent. More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names"),
						},
					}),
				},
			}),
			"vsphere_volume": pvBlock("Represents a vSphere volume attached and mounted on kubelets host machine", false, 1, schema.NestedBlockObject{
				Attributes: map[string]schema.Attribute{
					"fs_type":     pvString("Filesystem type to mount. Must be a filesystem type supported by the host operating system. Ex. \"ext4\", \"xfs\", \"ntfs\". Implicitly inferred to be \"ext4\" if unspecified.", ""),
					"volume_path": pvRequiredString("Path that identifies vSphere volume vmdk"),
				},
			}),
		},
	})
}
