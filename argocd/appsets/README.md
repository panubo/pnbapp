# ArgoCD ApplicationSets

These ApplicationSets are the second layer of config when managing cluster(s) with ArgoCD.

## Apps

Apps uses the git generator to search for config.yaml files in `apps/<cluster>/<app-project>/config.yaml`. Based on what it finds it will generate Applications.

## Cluster Resources

Cluster Resources uses the git generator to create an app to load Kubernetes resources from `cluster-resources/<cluster>/`.

## Upgrading

```
# Git merge-file is an easy way to update these appset files without needing to reapply changes (such as git repo addresses)
# git merge-file mine.txt base.txt their.txt
git merge-file control/control-XXXX/apps.yaml <PATH TO PNBAPP>/argocd/appsets/v1.1/apps.yaml <PATH TO PNBAPP>/argocd/appsets/v2/apps.yaml
```

**Apps v1 to v2 upgrade**

Before upgrading from Apps v1 to Apps v2 you MUST upgrade and apply v1.1.

Apps v2 renames applications, to avoid deleting resources from target clusters v1.1 enables preserveResourcesOnDeletion=true to prevent deletion. When v2 is applied existing resources will be adopted.

## Credits

These ApplicationSets are adapted from [kubecodex](https://github.com/TheCodingSheikh/kubecodex) by TheCodingSheikh
